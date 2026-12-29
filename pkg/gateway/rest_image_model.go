// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// EventProviderImageModelChanged is the audit event of every change through
// PUT and DELETE /api/v1/providers/image-model.
const EventProviderImageModelChanged = "provider.image_model.changed"

// errImageModelUnchanged ends a write that would change nothing.
var errImageModelUnchanged = errors.New("image model unchanged")

// HandleImageModel handles GET, PUT and DELETE /api/v1/providers/image-model.
// adminWrap answers 401 and 503 before it.
func (a *restAPI) HandleImageModel(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		a.getImageModel(w)
	case http.MethodPut:
		a.putImageModel(w, r)
	case http.MethodDelete:
		a.deleteImageModel(w, r)
	default:
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

// HandleImageModels handles GET /api/v1/providers/image-models.
func (a *restAPI) HandleImageModels(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		jsonErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	jsonOK(w, a.imageModels.List(r.Context(), a.agentLoop.GetConfig(), a.credStore, ""))
}

func (a *restAPI) getImageModel(w http.ResponseWriter) {
	model, chosen := providers.ImageModelInUse(a.agentLoop.GetConfig(), a.credStore)
	if !chosen {
		jsonErr(w, http.StatusNotFound, "no image model")
		return
	}
	jsonOK(w, model)
}

func (a *restAPI) putImageModel(w http.ResponseWriter, r *http.Request) {
	var req gen.ImageModelUpdateRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		jsonErr(w, http.StatusBadRequest,
			fmt.Sprintf("request body does not match ImageModelUpdateRequest: %v", err))
		return
	}
	// The body is one JSON document. Anything after it, also a body that
	// is longer than the limit, refuses the whole request.
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		jsonErr(w, http.StatusBadRequest,
			"request body does not match ImageModelUpdateRequest: more than one JSON document")
		return
	}
	next := config.ImageCreationModel{Provider: strings.TrimSpace(req.Provider), Model: strings.TrimSpace(req.Model)}
	if !a.writeImageModel(w, r, &next) {
		return
	}
	// The answer is what this save stored, whatever another save did since.
	jsonOK(w, providers.ImageModelWithState(next, a.agentLoop.GetConfig(), a.credStore))
}

func (a *restAPI) deleteImageModel(w http.ResponseWriter, r *http.Request) {
	if a.writeImageModel(w, r, nil) {
		w.WriteHeader(http.StatusNoContent)
	}
}

// writeImageModel stores next, or removes the stored pair when next is nil. The
// save itself puts the change in use. It returns true when next is stored and in
// use; otherwise it has answered.
func (a *restAPI) writeImageModel(w http.ResponseWriter, r *http.Request, next *config.ImageCreationModel) bool {
	// The pair in use is read under the lock that orders the writers, so no
	// other save can put another pair in use between this read and the
	// write. It is read before config.json is locked: the lock of the
	// running config is never taken inside the lock of config.json.
	if next == nil {
		testseam.BeforeImageModelWrite("", "")
	} else {
		testseam.BeforeImageModelWrite(next.Provider, next.Model)
	}
	var running, old *config.ImageCreationModel
	var keys []configKeyPath
	readRunning := func() { running = a.agentLoop.GetConfig().Agents.Defaults.ImageCreationModel }
	_, err := a.safeUpdateConfigJSONRecordedAfter(applyFailedSourceRefresh, readRunning, func(m map[string]any) error {
		stored, err := config.DecodeDocument(m)
		if err != nil {
			return err
		}
		old = stored.Agents.Defaults.ImageCreationModel
		keys = changedImageModelKeys(old, next)
		if len(keys) == 0 {
			// Stored already. If an earlier save is not in use yet, saving again
			// has to put it in use.
			if keys = changedImageModelKeys(running, next); len(keys) == 0 {
				return errImageModelUnchanged
			}
		}
		if err := a.checkImageModel(old, next, stored); err != nil {
			return err
		}
		defaults := ensureMap(m, "agents", "defaults")
		if next == nil {
			delete(defaults, "image_creation_model")
			return nil
		}
		defaults["image_creation_model"] = map[string]any{"provider": next.Provider, "model": next.Model}
		return nil
	}, func() []configKeyPath { return keys })

	if errors.Is(err, errImageModelUnchanged) {
		return true
	}
	var refreshErr *configRefreshError
	if err != nil && !errors.As(err, &refreshErr) {
		if !writeRequestRefusal(w, err) {
			jsonServerFailure(w, http.StatusInternalServerError, "could not persist image model", err)
		}
		return false
	}
	a.auditImageModelChange(imageModelChangeByRequest(r), old, next)
	if refreshErr != nil {
		logsafeError("rest: image model saved but not refreshed", "cause", configWriteFailureKind(err))
		writeSavedNotRefreshed(w, savedNotRefreshedText, keys)
		return false
	}
	return true
}

// changedImageModelKeys names the values that differ. A pair that is there and
// one that is not always differ.
func changedImageModelKeys(before, after *config.ImageCreationModel) []configKeyPath {
	if before == nil && after == nil {
		return nil
	}
	var changed []string
	if before == nil || after == nil || before.Provider != after.Provider {
		changed = append(changed, "agents.defaults.image_creation_model.provider")
	}
	if before == nil || after == nil || before.Model != after.Model {
		changed = append(changed, "agents.defaults.image_creation_model.model")
	}
	return canonicalConfigKeys(changed...)
}

// checkImageModel is the check of every REST writer, with the field in the
// refusal.
func (a *restAPI) checkImageModel(old, next *config.ImageCreationModel, cfg *config.Config) error {
	err := images.CheckSetting(old, next, func(provider string) images.ProviderFacts {
		return providers.ImageProviderFacts(cfg, a.credStore, provider)
	})
	var refused *images.SettingError
	if errors.As(err, &refused) {
		return &requestRefusalError{msg: refused.Message, field: refused.Field}
	}
	return err
}

// checkImageModelInDocument checks the pair of a changed config document
// against the stored one. It returns both pairs for the audit entry of the
// write. A change that leaves the pair as it is stored gets no check, so it is
// saved or refused by its own rules only.
func (a *restAPI) checkImageModelInDocument(
	stored, changed map[string]any,
) (old, next *config.ImageCreationModel, err error) {
	if reflect.DeepEqual(storedImageModelValues(stored), storedImageModelValues(changed)) {
		return nil, nil, nil
	}
	before, err := config.DecodeDocument(stored)
	if err != nil {
		return nil, nil, fmt.Errorf("stored config does not decode: %w", err)
	}
	after, err := config.DecodeDocument(changed)
	if err != nil {
		return nil, nil, fmt.Errorf("changed config does not decode: %w", err)
	}
	old, next = before.Agents.Defaults.ImageCreationModel, after.Agents.Defaults.ImageCreationModel
	return old, next, a.checkImageModel(old, next, after)
}

// storedImageModelValues collects the raw values of
// agents.defaults.image_creation_model in a config document, by the path they
// stand under. It finds every spelling of the keys that the load binds to the
// setting.
func storedImageModelValues(doc map[string]any) map[string]any {
	found := map[string]any{}
	var walk func(at map[string]any, path string, names []string)
	walk = func(at map[string]any, path string, names []string) {
		for key, value := range at {
			if jsonFoldKey(key) != jsonFoldKey(names[0]) {
				continue
			}
			if len(names) == 1 {
				found[path+key] = value
			} else if section, ok := value.(map[string]any); ok {
				walk(section, path+key+".", names[1:])
			}
		}
	}
	walk(doc, "", []string{"agents", "defaults", "image_creation_model"})
	return found
}

// imageModelChange says who changed the image model, as far as the way of the
// change knows it: a request of the web app or the API, or a tool call of an
// agent.
type imageModelChange struct {
	request   *http.Request // nil for a tool call
	agentID   string
	sessionID string
}

func imageModelChangeByRequest(r *http.Request) imageModelChange {
	return imageModelChange{request: r}
}

// auditImageModelChangeByAgent writes the audit entry for a change of the image
// model that an agent made with set_config. ctx is the context of the tool
// call.
func (a *restAPI) auditImageModelChangeByAgent(ctx context.Context, old, next *config.ImageCreationModel) {
	a.auditImageModelChange(imageModelChange{
		agentID: tools.ToolAgentID(ctx), sessionID: tools.ToolTranscriptSessionID(ctx),
	}, old, next)
}

// auditImageModelChange writes provider.image_model.changed. It is the one
// place for every way of changing the image model (the settings route, PUT
// /api/v1/config, set_config and removing the provider the image model names),
// called once after config.json was written.
// It writes nothing when old and next are the same pair. It never fails the
// change, as for the default model.
func (a *restAPI) auditImageModelChange(by imageModelChange, old, next *config.ImageCreationModel) {
	if a.auditor == nil || len(changedImageModelKeys(old, next)) == 0 {
		return
	}
	var before, after config.ImageCreationModel // empty = none chosen
	if old != nil {
		before = *old
	}
	if next != nil {
		after = *next
	}
	details := map[string]any{
		"old_provider": before.Provider,
		"old_model":    before.Model,
		"new_provider": after.Provider,
		"new_model":    after.Model,
	}
	entry := &audit.Entry{
		Event:     EventProviderImageModelChanged,
		Decision:  audit.DecisionAllow,
		AgentID:   by.agentID,
		SessionID: by.sessionID,
		Details:   details,
	}
	if by.request != nil {
		entry.User = auditActor(by.request)
		details["source_ip"] = a.clientIPWithLiveFallback(by.request)
	}
	if err := a.auditor.Log(entry); err != nil {
		slog.Warn("audit write failed", "event", EventProviderImageModelChanged, "error", err)
	}
}

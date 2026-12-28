// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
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
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		jsonErr(w, http.StatusBadRequest,
			fmt.Sprintf("request body does not match ImageModelUpdateRequest: %v", err))
		return
	}
	next := config.ImageCreationModel{Provider: strings.TrimSpace(req.Provider), Model: strings.TrimSpace(req.Model)}

	var old config.ImageCreationModel
	err := a.safeUpdateConfigJSON(func(m map[string]any) error {
		stored, err := config.DecodeDocument(m)
		if err != nil {
			return err
		}
		pair := stored.Agents.Defaults.ImageCreationModel
		if pair != nil {
			if *pair == next {
				return errImageModelUnchanged
			}
			old = *pair
		}
		if err := a.checkImageModel(pair, &next, stored); err != nil {
			return err
		}
		ensureMap(m, "agents", "defaults")["image_creation_model"] = map[string]any{
			"provider": next.Provider, "model": next.Model,
		}
		return nil
	})
	if a.finishImageModelWrite(w, r, err, old, next, "saved") {
		a.getImageModel(w)
	}
}

func (a *restAPI) deleteImageModel(w http.ResponseWriter, r *http.Request) {
	var old config.ImageCreationModel
	err := a.safeUpdateConfigJSON(func(m map[string]any) error {
		stored, err := config.DecodeDocument(m)
		if err != nil {
			return err
		}
		pair := stored.Agents.Defaults.ImageCreationModel
		if pair == nil {
			return errImageModelUnchanged
		}
		old = *pair
		delete(ensureMap(m, "agents", "defaults"), "image_creation_model")
		return nil
	})
	if a.finishImageModelWrite(w, r, err, old, config.ImageCreationModel{}, "removed") {
		w.WriteHeader(http.StatusNoContent)
	}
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
// against the stored one.
func (a *restAPI) checkImageModelInDocument(stored, changed map[string]any) error {
	before, err := config.DecodeDocument(stored)
	if err != nil {
		return fmt.Errorf("stored config does not decode: %w", err)
	}
	after, err := config.DecodeDocument(changed)
	if err != nil {
		return fmt.Errorf("changed config does not decode: %w", err)
	}
	return a.checkImageModel(before.Agents.Defaults.ImageCreationModel, after.Agents.Defaults.ImageCreationModel, after)
}

// finishImageModelWrite answers every failure of a write, records the change
// and waits for the reload. It returns true when the caller has to answer.
// done is "saved" or "removed".
func (a *restAPI) finishImageModelWrite(w http.ResponseWriter, r *http.Request, err error, old, next config.ImageCreationModel, done string) bool {
	if errors.Is(err, errImageModelUnchanged) {
		return true
	}
	// The file was written, but the running config was not replaced.
	var refreshErr *configRefreshError
	written := err == nil || errors.As(err, &refreshErr)
	if !written {
		if !writeRequestRefusal(w, err) {
			jsonServerFailure(w, http.StatusInternalServerError, "could not persist image model", err)
		}
		return false
	}

	a.auditImageModelChange(r, old, next)

	reason := ""
	if refreshErr != nil {
		logsafeError("rest: image model written but not applied", "error", err)
		reason = "the running settings could not be updated"
	} else if confirmed, reloadErr := a.triggerReloadAndWaitOutcome(); reloadErr != nil {
		reason = reloadErr.Error()
	} else if !confirmed {
		reason = "reload did not confirm within the wait deadline"
	}
	if reason != "" {
		jsonErr(w, http.StatusInternalServerError,
			fmt.Sprintf("image model %s but config reload failed: %s", done, reason))
		return false
	}
	return true
}

// auditImageModelChange never fails the request, as for the default model.
func (a *restAPI) auditImageModelChange(r *http.Request, old, next config.ImageCreationModel) {
	if a.auditor == nil {
		return
	}
	if err := a.auditor.Log(&audit.Entry{
		Event:    EventProviderImageModelChanged,
		Decision: audit.DecisionAllow,
		User:     auditActor(r),
		Details: map[string]any{
			"old_provider": old.Provider,
			"old_model":    old.Model,
			"new_provider": next.Provider,
			"new_model":    next.Model,
			"source_ip":    a.clientIPWithLiveFallback(r),
		},
	}); err != nil {
		slog.Warn("audit write failed", "event", EventProviderImageModelChanged, "error", err)
	}
}

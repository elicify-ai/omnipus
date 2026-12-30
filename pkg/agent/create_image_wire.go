package agent

import (
	"context"
	"errors"
	"regexp"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// registerCreateImage gives the agent the picture tool. Always, and the same
// for every agent: whether a picture can be made is decided on each call from
// the present config, the present key store and the shared model list, so a
// change of the image setting needs no rebuilt agent (#2310 FR-10).
func (al *AgentLoop) registerCreateImage(agent *AgentInstance, cfg *config.Config, allowRead []*regexp.Regexp) {
	maxPictureBytes := int64(cfg.Agents.Defaults.GetMaxMediaSize())
	agent.Tools.RegisterReplacing(tools.NewCreateImageTool(tools.CreateImageDeps{
		AgentHome:       agent.Home,
		Restrict:        cfg.Agents.Defaults.RestrictToWorkspace,
		AllowPaths:      allowRead,
		MediaStore:      al.GetMediaStore(),
		MaxPictureBytes: maxPictureBytes,
		Setting:         al.imageSetting,
		Facts:           al.imageFacts,
		CanChange:       al.imageCanChange,
		Caller: func(provider string, recheck func() error) (images.Caller, error) {
			return providers.NewImageCaller(provider, maxPictureBytes, al.imageStores, recheck)
		},
		Record: al.recordImageCall(agent.ID),
	}))
}

// imageStores returns the present config and key store.
func (al *AgentLoop) imageStores() (*config.Config, *credentials.Store) {
	al.mu.RLock()
	defer al.mu.RUnlock()
	store := providers.DefaultCredentialStore
	if al.sysagentDeps != nil && al.sysagentDeps.CredStore != nil {
		store = al.sysagentDeps.CredStore
	}
	return al.cfg, store
}

// imageSetting returns a copy of the chosen image model, nil if none.
func (al *AgentLoop) imageSetting() *config.ImageCreationModel {
	cfg := al.GetConfig()
	if cfg == nil || cfg.Agents.Defaults.ImageCreationModel.IsZero() {
		return nil
	}
	chosen := *cfg.Agents.Defaults.ImageCreationModel
	return &chosen
}

// imageFacts reads what is stored about provider, without a request.
func (al *AgentLoop) imageFacts(provider string) images.ProviderFacts {
	cfg, store := al.imageStores()
	return providers.ImageProviderFacts(cfg, store, provider)
}

// imageCanChange asks the list the settings screen uses; nil = not known.
func (al *AgentLoop) imageCanChange(provider, model string) *bool {
	al.mu.RLock()
	var list *providers.ImageModels
	if al.sysagentDeps != nil {
		list = al.sysagentDeps.ImageModels
	}
	al.mu.RUnlock()
	if list == nil {
		return nil
	}
	return list.CanChange(provider, model)
}

// recordImageCall counts one picture in the chat record of the turn that asked
// for it (FR-39). The store is read on each call: it is replaced on a reload.
func (al *AgentLoop) recordImageCall(agentID string) tools.ImageRecorder {
	return func(ctx context.Context, call tools.ImageCall) error {
		store := al.GetSessionStore()
		sessionID := tools.ToolTranscriptSessionID(ctx)
		switch {
		case store == nil:
			return errors.New("image call not counted: no chat record store")
		case sessionID == "":
			return errors.New("image call not counted: the call has no chat record")
		}
		asking := tools.ToolAgentID(ctx)
		if asking == "" {
			asking = agentID
		}
		if ts := turnStateFromContext(ctx); ts != nil && ts.transcriptStore == store {
			ctx = ts.toolChatWriteContext(ctx, sessionID)
		}
		return store.AppendImageCall(ctx, sessionID, session.ImageCall{
			CallID:   call.CallID,
			AgentID:  asking,
			Provider: call.Provider,
			Model:    call.Model,
			Usage:    call.Usage,
		})
	}
}

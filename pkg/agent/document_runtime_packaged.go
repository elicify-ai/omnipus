// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"sync"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
)

// packagedDocumentResolution is the one resolution of the packaged
// "documents" release component per process (P8 §3.2): selection happens at
// start, and resolving re-hashes every file of the component, so each agent
// instance reuses it. A component installed or changed after start is the
// resolver's "after start" refusal on the next process start, never a silent
// swap mid-run.
var packagedDocumentResolution struct {
	once     sync.Once
	identity documentruntime.PackagedRuntime
}

// selectPackagedDocumentRuntime returns the verified packaged document Python
// for an agent's document layout, or zero (P8 §7.1 d). A missing component —
// or a resolver that cannot be built — keeps today's unpackaged layout
// silently (the documented environment_setup route); a damaged, unsafe,
// outside-own or after-start component, or one an agent write authority from
// cfg overlaps, is refused with a Warn in the person-readable wording and
// never replaced by any other interpreter. Path grants are not consulted
// here: none exist at start, and the bash and setup tools re-check every
// writer (grants included) at each use.
func selectPackagedDocumentRuntime(cfg *config.Config) documentruntime.PackagedRuntime {
	home := config.OmnipusHomeDir()
	packagedDocumentResolution.once.Do(func() {
		resolver, err := component.NewResolver(home)
		if err != nil {
			logger.InfoCF("agent", "Packaged document Python not selected: its install location is unknown",
				map[string]any{"error": err.Error()})
			return
		}
		identity, problem := preview.SelectDocumentRuntime(resolver, nil)
		if problem != nil {
			if problem.Status != component.StatusMissing {
				logger.WarnCF("agent", preview.DocumentRuntimeRefusalText(problem), nil)
			}
			return
		}
		packagedDocumentResolution.identity = identity
	})
	identity := packagedDocumentResolution.identity
	if problem := preview.DocumentRuntimeUsable(identity, preview.ConfiguredWriteRoots(home, cfg, nil)); problem != nil {
		logger.WarnCF("agent", preview.DocumentRuntimeRefusalText(problem), nil)
		return documentruntime.PackagedRuntime{}
	}
	return identity
}

// documentWriteRoots is the write-authority source the bash and setup tools'
// per-use writer exclusion reads at every call (P8 §7.1 d): the same source
// the document preview service gets (gateway_boot.go::startDocumentPreview)
// — the current configuration and every session's approved write grants.
func (al *AgentLoop) documentWriteRoots() []component.WriteRoot {
	return preview.ConfiguredWriteRoots(config.OmnipusHomeDir(), al.GetConfig(), al.ApprovalGrants().AllPathGrants())
}

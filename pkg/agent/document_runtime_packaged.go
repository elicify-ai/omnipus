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
// swap mid-run. refusal keeps a non-missing resolver refusal for every agent
// built in this process.
var packagedDocumentResolution struct {
	once     sync.Once
	identity documentruntime.PackagedRuntime
	refusal  string
}

// selectPackagedDocumentRuntime returns the verified packaged document Python
// for an agent's document layout, or zero with the reason it was rejected
// (P8 §7.1 d, §3.2). A missing component — or a resolver that cannot be
// built — keeps today's unpackaged layout silently (the documented
// environment_setup route) and returns no reason. A damaged, unsafe,
// outside-own or after-start component, or one an agent write authority from
// cfg overlaps, is refused: zero identity plus the person-readable reason,
// which is also logged at Warn and which the bash and setup tools repeat in
// their results. It is never replaced by any other interpreter. Path grants
// are not consulted here: none exist at start, and the bash and setup tools
// re-check every writer (grants included) at each use.
func selectPackagedDocumentRuntime(cfg *config.Config) (documentruntime.PackagedRuntime, string) {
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
				packagedDocumentResolution.refusal = preview.DocumentRuntimeRefusalText(problem)
				logger.WarnCF("agent", packagedDocumentResolution.refusal, nil)
			}
			return
		}
		packagedDocumentResolution.identity = identity
	})
	identity, refusal := packagedDocumentResolution.identity, packagedDocumentResolution.refusal
	if refusal != "" {
		return documentruntime.PackagedRuntime{}, refusal
	}
	if problem := preview.DocumentRuntimeUsable(identity, preview.ConfiguredWriteRoots(home, cfg, nil)); problem != nil {
		refusal = preview.DocumentRuntimeRefusalText(problem)
		logger.WarnCF("agent", refusal, nil)
		return documentruntime.PackagedRuntime{}, refusal
	}
	return identity, ""
}

// documentWriteRoots is the write-authority source the bash and setup tools'
// per-use writer exclusion reads at every call (P8 §7.1 d): the same source
// the document preview service gets (gateway_boot.go::startDocumentPreview)
// — the current configuration and every session's approved write grants.
func (al *AgentLoop) documentWriteRoots() []component.WriteRoot {
	return preview.ConfiguredWriteRoots(config.OmnipusHomeDir(), al.GetConfig(), al.ApprovalGrants().AllPathGrants())
}

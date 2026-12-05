// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
)

// P8 WP-1 phase 1: the selection and writer-exclusion interface of the
// packaged "documents" release component (design §7.1 c). These are stubs
// with the agreed signatures only; nothing calls them yet and they carry no
// behaviour. The implementation (delegating to component.FirstOverlap) lands
// in WP-1 phase 2.

// DocumentRuntimeResolver is satisfied by *component.Resolver.
type DocumentRuntimeResolver interface {
	Resolve(kind component.Kind) (*component.Component, *component.ComponentError)
}

// SelectDocumentRuntime resolves the packaged documents component and
// applies the AD-4 writer exclusion against roots. It never falls back:
//   - missing component  -> zero, &ComponentError{Status: StatusMissing}
//     (the caller keeps today's unpackaged layout)
//   - damaged / unsafe / outside-own / after-start -> zero, the resolver's error
//   - any root overlaps  -> zero, &ComponentError{Status: StatusUnsafe, Reason: <overlap.Grant>}
//   - otherwise          -> the identity, nil
//
// Phase-1 stub: returns the zero identity and nil.
func SelectDocumentRuntime(r DocumentRuntimeResolver, roots []component.WriteRoot) (documentruntime.PackagedRuntime, *component.ComponentError) {
	return documentruntime.PackagedRuntime{}, nil
}

// DocumentRuntimeUsable is the per-use check: nil when no root overlaps
// p.Root (component.FirstOverlap), else StatusUnsafe naming the grant.
// A zero p returns nil (nothing to protect).
//
// Phase-1 stub: returns nil.
func DocumentRuntimeUsable(p documentruntime.PackagedRuntime, roots []component.WriteRoot) *component.ComponentError {
	return nil
}

// DocumentRuntimeRefusalText is the one person-readable sentence for a
// refusal, in the rendererComponent wording pattern, e.g.
// "Document Python is in a folder an agent can write (<grant>); disabled until that access is removed".
//
// Phase-1 stub: returns the empty string.
func DocumentRuntimeRefusalText(e *component.ComponentError) string {
	return ""
}

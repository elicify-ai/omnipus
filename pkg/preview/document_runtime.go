// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package preview

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
)

// The packaged "documents" release component (P8 design §3.2–3.4, §7.1 c):
// selection at gateway start and the AD-4 writer exclusion at selection and
// at every use. pkg/documentruntime only receives the verified identity this
// file produces; it never resolves or checks overlap itself (it must not
// import component or preview: component already imports documentruntime).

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
// A nil resolver, or a resolver that returns neither a component nor an
// error, is reported as damaged: there is nothing verified to select.
func SelectDocumentRuntime(r DocumentRuntimeResolver, roots []component.WriteRoot) (documentruntime.PackagedRuntime, *component.ComponentError) {
	if r == nil {
		return documentruntime.PackagedRuntime{}, &component.ComponentError{Status: component.StatusDamaged, Reason: "no component resolver"}
	}
	comp, problem := r.Resolve(component.KindDocuments)
	if problem != nil {
		return documentruntime.PackagedRuntime{}, problem
	}
	identity, problem := packagedIdentity(comp)
	if problem != nil {
		return documentruntime.PackagedRuntime{}, problem
	}
	if problem := DocumentRuntimeUsable(identity, roots); problem != nil {
		return documentruntime.PackagedRuntime{}, problem
	}
	return identity, nil
}

// packagedIdentity turns a verified component into the plain-string
// identity documentruntime carries. Root and Executable are already the
// verified real paths (component.load); Bin is resolved here and must stay
// inside Root, the same containment rule the executable passed.
func packagedIdentity(comp *component.Component) (documentruntime.PackagedRuntime, *component.ComponentError) {
	if comp == nil || comp.Manifest == nil || comp.Root == "" || comp.Executable == "" {
		return documentruntime.PackagedRuntime{}, &component.ComponentError{Status: component.StatusDamaged, Reason: "resolver returned no verified component"}
	}
	bin, err := filepath.EvalSymlinks(filepath.Join(comp.Root, "bin"))
	if err != nil {
		return documentruntime.PackagedRuntime{}, &component.ComponentError{Status: component.StatusDamaged, Reason: fmt.Sprintf("bin folder unreadable: %v", err)}
	}
	if !pathInside(bin, comp.Root) {
		return documentruntime.PackagedRuntime{}, &component.ComponentError{Status: component.StatusDamaged, Reason: "bin folder resolves outside the component folder"}
	}
	return documentruntime.PackagedRuntime{
		Root:        comp.Root,
		Bin:         bin,
		Python:      comp.Executable,
		Fingerprint: comp.Manifest.FileListSHA256,
	}, nil
}

// pathInside reports whether p is root or below it (both already real paths).
func pathInside(p, root string) bool {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// DocumentRuntimeUsable is the per-use check: nil when no root overlaps
// p.Root (component.FirstOverlap), else StatusUnsafe naming the grant.
// A zero p returns nil (nothing to protect).
func DocumentRuntimeUsable(p documentruntime.PackagedRuntime, roots []component.WriteRoot) *component.ComponentError {
	if p.IsZero() {
		return nil
	}
	if overlap := component.FirstOverlap(p.Root, roots); overlap != nil {
		grant := overlap.Grant
		if grant == "" {
			grant = "an agent write authority"
		}
		return &component.ComponentError{Status: component.StatusUnsafe, Reason: grant}
	}
	return nil
}

// DocumentRuntimeRefusalText is the one person-readable sentence for a
// refusal, in the rendererComponent wording pattern, e.g.
// "Document Python is in a folder an agent can write (<grant>); disabled until that access is removed".
// A nil problem has no text.
func DocumentRuntimeRefusalText(e *component.ComponentError) string {
	if e == nil {
		return ""
	}
	switch e.Status {
	case component.StatusMissing:
		return "Document Python is not installed (" + e.Reason + "); documents use environment_setup instead"
	case component.StatusUnsafe:
		return fmt.Sprintf("Document Python is in a folder an agent can write (%s); disabled until that access is removed", e.Reason)
	case component.StatusAfterStart:
		return fmt.Sprintf("Document Python was installed or changed after Omnipus started (%s); disabled until Omnipus restarts", e.Reason)
	case component.StatusOutsideOwn:
		return fmt.Sprintf("Document Python is outside Omnipus's own folder (%s); disabled", e.Reason)
	default:
		return fmt.Sprintf("Document Python is damaged (%s); disabled", e.Reason)
	}
}

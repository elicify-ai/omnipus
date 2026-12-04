package omnpkg_test

// LJT-04 (engine part), spec-large-files-jobs.md DLJ-4 and LJ-04: the shape
// digest is SHA-256 over a canonical JSON of the element list (type, source
// ID, owner, requires), the left_out rows (type, reason, source ID, sorted
// items) and the needs_secrets rows (name, kind, used by). File contents and
// sizes are not part of it. The expected digest is computed here from a
// hand-written canonical text, not from the implementation.

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func ljShape() omnpkg.PlanShape {
	return omnpkg.PlanShape{
		Elements: []omnpkg.ShapeElement{
			{Type: "agent", SourceID: "a1", Requires: []string{"skill:notes", "connector:github"}},
			{Type: "agent_memory", SourceID: "a1", Owner: "agent:a1"},
		},
		LeftOut: []omnpkg.ShapeLeftOut{
			{Type: "connector", Reason: "excluded", SourceID: "a1", Items: []string{"zeta", "alpha"}},
		},
		NeedsSecrets: []omnpkg.ShapeSecret{{Name: "GITHUB_TOKEN", Kind: "connector", UsedBy: "a1"}},
	}
}

func TestLJShapeDigestPinnedCanonicalForm(t *testing.T) {
	canonical := `{"v":1,"elements":[` +
		`{"type":"agent","source_id":"a1","owner":"","requires":["skill:notes","connector:github"]},` +
		`{"type":"agent_memory","source_id":"a1","owner":"agent:a1","requires":[]}],` +
		`"left_out":[{"type":"connector","reason":"excluded","source_id":"a1","items":["alpha","zeta"]}],` +
		`"needs_secrets":[{"name":"GITHUB_TOKEN","kind":"connector","used_by":"a1"}]}`
	sum := sha256.Sum256([]byte(canonical))
	want := hex.EncodeToString(sum[:])
	if got := omnpkg.ShapeDigest(ljShape()); got != want {
		t.Fatalf("digest %s, want %s (sha256 of the canonical text)", got, want)
	}

	empty := sha256.Sum256([]byte(`{"v":1,"elements":[],"left_out":[],"needs_secrets":[]}`))
	if got := omnpkg.ShapeDigest(omnpkg.PlanShape{}); got != hex.EncodeToString(empty[:]) {
		t.Fatalf("empty shape digest %s, want the digest of empty lists", got)
	}
}

func TestLJShapeDigestSensitivity(t *testing.T) {
	base := omnpkg.ShapeDigest(ljShape())

	changes := map[string]func(s *omnpkg.PlanShape){
		"element added": func(s *omnpkg.PlanShape) {
			s.Elements = append(s.Elements, omnpkg.ShapeElement{Type: "skill", SourceID: "notes"})
		},
		"source id":         func(s *omnpkg.PlanShape) { s.Elements[0].SourceID = "a2" },
		"type":              func(s *omnpkg.PlanShape) { s.Elements[0].Type = "skill" },
		"owner":             func(s *omnpkg.PlanShape) { s.Elements[1].Owner = "agent:a2" },
		"requires edge":     func(s *omnpkg.PlanShape) { s.Elements[0].Requires = s.Elements[0].Requires[:1] },
		"left_out reason":   func(s *omnpkg.PlanShape) { s.LeftOut[0].Reason = "not_in_this_version" },
		"left_out item":     func(s *omnpkg.PlanShape) { s.LeftOut[0].Items = append(s.LeftOut[0].Items, "beta") },
		"left_out row gone": func(s *omnpkg.PlanShape) { s.LeftOut = nil },
		"secret kind":       func(s *omnpkg.PlanShape) { s.NeedsSecrets[0].Kind = "provider" },
		"secret used_by":    func(s *omnpkg.PlanShape) { s.NeedsSecrets[0].UsedBy = "a2" },
		"secret name":       func(s *omnpkg.PlanShape) { s.NeedsSecrets[0].Name = "OTHER" },
		"field boundary":    func(s *omnpkg.PlanShape) { s.Elements[0].Type, s.Elements[0].SourceID = "agenta", "1" },
	}
	for name, change := range changes {
		s := ljShape()
		change(&s)
		if omnpkg.ShapeDigest(s) == base {
			t.Errorf("%s: digest did not change", name)
		}
	}

	// Item order inside a left_out row does not matter (items are sorted),
	// and the caller's slice is not reordered.
	s := ljShape()
	s.LeftOut[0].Items = []string{"alpha", "zeta"}
	if omnpkg.ShapeDigest(s) != base {
		t.Error("left_out item order changed the digest")
	}
	orig := ljShape()
	_ = omnpkg.ShapeDigest(orig)
	if orig.LeftOut[0].Items[0] != "zeta" {
		t.Error("ShapeDigest reordered the caller's items")
	}
}

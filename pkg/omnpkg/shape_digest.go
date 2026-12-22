package omnpkg

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

// PlanShape is what a review promised, without file contents or sizes
// (DLJ-4): the element list, the left_out rows and the needs_secrets rows.
// It is engine-internal and never on the wire. After INTERFACE DONE the
// review fills it from ManifestElement{Type, SourceID, Owner, Requires}.
type PlanShape struct {
	Elements     []ShapeElement
	LeftOut      []ShapeLeftOut
	NeedsSecrets []ShapeSecret
}

// ShapeElement is one planned element: type, source ID, owner reference
// ("" when it has none) and the references it requires, in plan order.
type ShapeElement struct {
	Type     string
	SourceID string
	Owner    string
	Requires []string
}

// ShapeLeftOut is one left_out row; Items are compared as a set.
type ShapeLeftOut struct {
	Type     string
	Reason   string
	SourceID string
	Items    []string
}

// ShapeSecret is one needs_secrets row.
type ShapeSecret struct {
	Name   string
	Kind   string
	UsedBy string
}

// canonical JSON forms: fixed member order, empty lists written as [].
type (
	shapeDoc struct {
		V            int            `json:"v"`
		Elements     []shapeElemDoc `json:"elements"`
		LeftOut      []shapeLODoc   `json:"left_out"`
		NeedsSecrets []shapeSecDoc  `json:"needs_secrets"`
	}
	shapeElemDoc struct {
		Type     string   `json:"type"`
		SourceID string   `json:"source_id"`
		Owner    string   `json:"owner"`
		Requires []string `json:"requires"`
	}
	shapeLODoc struct {
		Type     string   `json:"type"`
		Reason   string   `json:"reason"`
		SourceID string   `json:"source_id"`
		Items    []string `json:"items"`
	}
	shapeSecDoc struct {
		Name   string `json:"name"`
		Kind   string `json:"kind"`
		UsedBy string `json:"used_by"`
	}
)

// ShapeDigest is the lowercase hex SHA-256 of the shape's canonical JSON
// (version 1). The export job compares the digest of the rebuilt plan with
// the stored one and refuses plan_stale on a difference (LJ-04).
func ShapeDigest(s PlanShape) string {
	doc := shapeDoc{
		V:            1,
		Elements:     make([]shapeElemDoc, 0, len(s.Elements)),
		LeftOut:      make([]shapeLODoc, 0, len(s.LeftOut)),
		NeedsSecrets: make([]shapeSecDoc, 0, len(s.NeedsSecrets)),
	}
	for _, e := range s.Elements {
		doc.Elements = append(doc.Elements, shapeElemDoc{
			Type: e.Type, SourceID: e.SourceID, Owner: e.Owner, Requires: append([]string{}, e.Requires...),
		})
	}
	for _, l := range s.LeftOut {
		items := append([]string{}, l.Items...)
		sort.Strings(items)
		doc.LeftOut = append(doc.LeftOut, shapeLODoc{Type: l.Type, Reason: l.Reason, SourceID: l.SourceID, Items: items})
	}
	for _, n := range s.NeedsSecrets {
		doc.NeedsSecrets = append(doc.NeedsSecrets, shapeSecDoc(n))
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		// Only strings and ints: Marshal cannot fail on this document.
		panic("omnpkg: shape digest: " + err.Error())
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

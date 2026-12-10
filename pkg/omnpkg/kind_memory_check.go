package omnpkg

// kind_memory_check.go — the memory kind's reader rules and upload check
// (epic #1094 landing 1, slice B5, spec-b5-memory.md B5-10, B5-11, B5-19).
// Writer: BE6. The base reader has already refused dangling and
// not-allowed owners and duplicate refs (manifest_refs.go); Check adds the
// memory rules on top. Every refusal names package paths and refs only,
// never file content (B5-19): notes are parsed with the quiet parser.

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/memrooms"
)

// invalid_element details.reason values of the memory kind (B5-11).
const (
	memoryInvalidName        = "name"                // name outside B5-04 or SafePackagePath
	memoryInvalidNote        = "note"                // note not parseable, or its id is not its file name
	memoryInvalidMissing     = "missing_file"        // listed file absent from the payload
	memoryInvalidAgentAbsent = "agent_not_in_bundle" // summary of an agent that does not travel
)

// Check applies B5-10 and B5-11 to one memory element.
func (memoryKind) Check(el ManifestElement, m *Manifest, payload PayloadSource) error {
	if el.Schema > memorySchema {
		return newErr(CodeElementSchemaTooNew, "type", el.Type, "schema", strconv.Itoa(el.Schema))
	}
	owner, err := memoryCheckOwner(el, m)
	if err != nil {
		return err
	}
	for _, f := range el.Files {
		if err := memoryCheckFile(el, owner, m, payload, f); err != nil {
			return err
		}
	}
	return nil
}

// memoryCheckOwner applies the owner rules of B5-10: source_id equals
// owner, the owner is an agent or workspace ref, and that element travels
// in the bundle. Any failure is manifest_mismatch, reason owner_mismatch.
func memoryCheckOwner(el ManifestElement, m *Manifest) (ElementRef, error) {
	mismatch := newErr(CodeManifestMismatch, "reason", ManifestReasonOwnerMismatch, "element", el.Ref)
	if el.SourceID != el.Owner {
		return ElementRef{}, mismatch
	}
	typ, id, ok := strings.Cut(el.Owner, ":")
	if !ok || id == "" || (typ != ElementTypeAgent && typ != ElementTypeWorkspace) {
		return ElementRef{}, mismatch
	}
	owner := ElementRef{Type: typ, ID: id}
	if !memoryBundleHas(m, typ, id) {
		return ElementRef{}, mismatch
	}
	return owner, nil
}

// memoryBundleHas reports whether m carries an element of type typ with
// source id id.
func memoryBundleHas(m *Manifest, typ, id string) bool {
	if m == nil {
		return false
	}
	for _, e := range m.Elements {
		if e.Type == typ && e.SourceID == id {
			return true
		}
	}
	return false
}

// memoryCheckFile checks one listed file: in the owner's folder and the
// D5-1 layout for the owner type (B5-10, unsafe_path), then its name, size
// and content (B5-11).
func memoryCheckFile(el ManifestElement, owner ElementRef, m *Manifest, payload PayloadSource, f string) error {
	fileOwner, rel, ok := memoryRoomPath(f)
	if !ok || fileOwner != owner || !memoryInLayout(owner.Type, rel) {
		return newErr(CodeUnsafePath, "file", f, "reason", "outside the memory layout")
	}
	part, named := memoryPartOf(owner.Type, rel)
	if safe, _ := SafePackagePath(f); !safe || !named {
		return memoryInvalid(el, memoryInvalidName, f)
	}
	size, present := payload.Size(f)
	if !present {
		return memoryInvalid(el, memoryInvalidMissing, f)
	}
	if size > CapMemoryFileBytes {
		return memoryTooLarge(f)
	}
	switch part {
	case memoryPartNote:
		return memoryCheckNote(el, payload, f, rel)
	case memoryPartSummary:
		if !memoryBundleHas(m, ElementTypeAgent, memorySummaryAgent(rel)) {
			return memoryInvalid(el, memoryInvalidAgentAbsent, f)
		}
	}
	return nil
}

// memoryInLayout reports whether rel has one of the D5-1 shapes for an
// owner of ownerType: memories/<name> for both owners, retros/<day>/<name>
// for agents, carry-forward/<name> for workspaces. Names are B5-11's, not
// this check's.
func memoryInLayout(ownerType, rel string) bool {
	segs := strings.Split(rel, "/")
	switch {
	case len(segs) == 2 && segs[0] == memoryNotesDir:
		return true
	case len(segs) == 3 && segs[0] == memoryRetrosDir:
		return ownerType == ElementTypeAgent
	case len(segs) == 2 && segs[0] == memoryCarryDir:
		return ownerType == ElementTypeWorkspace
	}
	return false
}

// memoryCheckNote reads one note within the cap, parses it with the quiet
// parser (no log, B5-19) and requires its id to be its file name (B5-11).
func memoryCheckNote(el ManifestElement, payload PayloadSource, f, rel string) error {
	rc, err := payload.Open(f)
	if err != nil {
		return memoryInvalid(el, memoryInvalidMissing, f)
	}
	raw, err := io.ReadAll(io.LimitReader(rc, CapMemoryFileBytes+1))
	if cerr := rc.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("omnpkg: memory: read %s: %w", f, err)
	}
	if int64(len(raw)) > CapMemoryFileBytes {
		return memoryTooLarge(f)
	}
	mf, _, err := memrooms.ParseMemoryFileQuiet(raw)
	if err != nil || mf.Frontmatter.ID != memoryNoteID(rel) {
		return memoryInvalid(el, memoryInvalidNote, f)
	}
	return nil
}

// memoryInvalid is the B5-11 refusal: invalid_element naming the element
// type, the memory ref and the package path. A bundle written before format 3
// carries no ref (the reader fills one for agent elements only), so the ref is
// the one the element must carry, "<type>:<source_id>" (CA ruling 180 item 2).
func memoryInvalid(el ManifestElement, reason, file string) *PackageError {
	ref := el.Ref
	if ref == "" {
		ref = elementRef(el)
	}
	return newErr(CodeInvalidElement, "element_type", ElementTypeAgentMemory,
		"element", ref, "file", file, "reason", reason)
}

// memoryTooLarge is the reader's cap-row refusal for one memory file
// (package_too_large, limit "file", type agent_memory: the row CapForElement
// gives a registered memory kind from Info().MaxFileBytes), naming the
// file. Built directly so it holds before the kind is registered.
func memoryTooLarge(file string) *PackageError {
	pe := EntryCap{MaxBytes: CapMemoryFileBytes, Limit: limitFile, Type: ElementTypeAgentMemory}.refusal()
	pe.Detail["file"] = file
	return pe
}

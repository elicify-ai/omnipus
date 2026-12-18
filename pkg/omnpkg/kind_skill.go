package omnpkg

// kind_skill.go — the skill kind, export side (epic #1094 landing 1, slice
// B3, spec-b3-skills r6: D3-1 to D3-5, D3-12, B3S-01 to B3S-12; base S3).
// Info, Catalog, Dependencies, Owned, Collect and Check. The import side is
// kind_skill_import.go; the store-side helpers are pkg/skills
// package_export.go and package_import.go.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/skillname"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

// Skill kind constants (D3-3, D3-5).
const (
	skillPrefix       = "omnipus/skills/"
	skillMaxFileBytes = 10 << 20
	skillKindLabel    = "Skills"
	// skillInstruction is the instruction file every skill holds.
	skillInstruction = "SKILL.md"
)

// Left-out reasons the skill kind writes (B3S-06; contract left_out reasons).
const (
	skillReasonBuiltin      = "builtin_skill"
	skillReasonNotInstalled = "not_installed"
)

type skillKind struct{}

func init() { RegisterKind(skillKind{}) }

func (skillKind) Info() KindInfo {
	return KindInfo{
		Type:          ElementTypeSkill,
		Schema:        1,
		Prefix:        skillPrefix,
		MaxFileBytes:  skillMaxFileBytes,
		Order:         OrderSkill,
		WritePhase:    PhaseBeforeAgents,
		PublishPhase:  PhaseBeforeAgents,
		LabelOne:      "skill",
		LabelMany:     skillKindLabel,
		ClaimsLeftOut: []string{LeftOutTypeSkill},
		FreeTextNoun:  "skill files",
	}
}

// skillsRoot is the install's skills registry folder.
func skillsRoot(h Host) string { return filepath.Join(h.Home(), "skills") }

func (skillKind) Catalog(h Host) ([]CatalogItem, error) {
	list, err := skills.ExportableSkills(skillsRoot(h))
	if err != nil {
		return nil, err
	}
	out := make([]CatalogItem, 0, len(list))
	for _, s := range list {
		if h.IsBuiltinSkill(s.Slug) {
			continue
		}
		out = append(out, CatalogItem{
			Ref: ElementTypeSkill + ":" + s.Slug, Kind: ElementTypeSkill, ID: s.Slug, Name: s.DisplayName,
			Exportable:    true,
			ExcludeEffect: "Agents that use it use a skill with the same name on the other install, if it has one.",
		})
	}
	return out, nil
}

// agentSkillNames reads the skills list of a stored agent record.
func agentSkillNames(h Host, agentID string) ([]string, error) {
	raw, err := h.AgentRecord(agentID)
	if err != nil {
		return nil, err
	}
	var v struct {
		Skills []string `json:"skills"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("omnpkg: read skills of agent %s: %w", agentID, err)
	}
	return v.Skills, nil
}

// skillUse is how one name an agent lists resolves here.
type skillUse struct {
	slug      string // the installed folder slug ("" when not installed)
	builtin   bool
	installed bool
}

func resolveSkillUse(h Host, root, name string) (skillUse, error) {
	if !skillname.Valid(name) {
		return skillUse{}, nil
	}
	if h.IsBuiltinSkill(name) || skills.IsBuiltin(name) {
		return skillUse{slug: name, builtin: true, installed: true}, nil
	}
	slug, ok, err := skills.ResolveInstalledSlug(root, name)
	if err != nil || !ok {
		return skillUse{}, err
	}
	if h.IsBuiltinSkill(slug) || skills.IsBuiltin(slug) {
		return skillUse{slug: slug, builtin: true, installed: true}, nil
	}
	return skillUse{slug: slug, installed: true}, nil
}

// Dependencies: the exportable skills the chosen agents name (D3-2), by
// installed folder slug; order by skill key, then slug.
func (skillKind) Dependencies(h Host, chosen []ElementRef) ([]ElementRef, error) {
	root := skillsRoot(h)
	seen := map[string]bool{}
	var slugs []string
	for _, ref := range chosen {
		if ref.Type != ElementTypeAgent {
			continue
		}
		names, err := agentSkillNames(h, ref.ID)
		if err != nil {
			return nil, err
		}
		for _, n := range names {
			u, err := resolveSkillUse(h, root, n)
			if err != nil {
				return nil, err
			}
			if u.installed && !u.builtin && !seen[u.slug] {
				seen[u.slug] = true
				slugs = append(slugs, u.slug)
			}
		}
	}
	sortSkillSlugs(slugs)
	out := make([]ElementRef, 0, len(slugs))
	for _, s := range slugs {
		out = append(out, ElementRef{Type: ElementTypeSkill, ID: s})
	}
	return out, nil
}

func sortSkillSlugs(s []string) {
	sort.Slice(s, func(i, j int) bool {
		a, b := skills.SkillKey(s[i]), skills.SkillKey(s[j])
		if a != b {
			return a < b
		}
		return s[i] < s[j]
	})
}

func (skillKind) Owned(Host, ElementRef, []string) ([]ElementRef, error) { return nil, nil }

// Collect captures each skill under the skills lock (B3S-04) and builds its
// element (D3-3), review row (B3S-05) and left-out rows (B3S-06).
func (skillKind) Collect(_ context.Context, h Host, refs []ElementRef) (KindCapture, error) {
	root := skillsRoot(h)
	var kc KindCapture
	var slugs []string
	for _, r := range refs {
		if r.Type == ElementTypeSkill {
			slugs = append(slugs, r.ID)
		}
	}
	sortSkillSlugs(slugs)
	requiredBy := selectionRequiredBy(h)
	var sroot *os.Root
	if len(slugs) > 0 {
		r, err := os.OpenRoot(root)
		switch {
		case err == nil:
			defer r.Close()
			sroot = r
		case !errors.Is(err, fs.ErrNotExist):
			return KindCapture{}, fmt.Errorf("omnpkg: open skills folder: %w", err)
		}
		// No skills folder: the capture below answers skill_not_found
		// before any file is read.
	}
	for _, slug := range slugs {
		if h.IsBuiltinSkill(slug) {
			return KindCapture{}, newErr(CodeExportSelectionInvalid, "reason", "built_in_skill", "skill", slug)
		}
		var be BundleElement
		var row ItemRow
		var readErr error
		capt, err := skills.CaptureForExportFn(root, slug, func(c *skills.ExportCapture) error {
			if sroot == nil {
				readErr = errors.New("omnpkg: skills folder appeared during export")
				return readErr
			}
			be, row, readErr = skillElement(h, sroot, c)
			return readErr
		})
		if readErr != nil {
			return KindCapture{}, readErr
		}
		if err != nil {
			return KindCapture{}, skillCaptureErr(slug, err)
		}
		row.RequiredBy = requiredBy[ElementTypeSkill+":"+slug]
		kc.Elements = append(kc.Elements, be)
		kc.Rows = append(kc.Rows, row)
		if len(capt.Hidden) > 0 {
			kc.LeftOut = append(kc.LeftOut, LeftOutItem{
				Type: LeftOutTypeSkill, Reason: LeftOutReasonNotCarried, Ref: row.Ref,
				Items:   append([]string(nil), capt.Hidden...),
				Message: "Hidden files are not included: " + strings.Join(capt.Hidden, ", ") + ".",
			})
		}
	}
	rows, err := skillAgentRows(h, root)
	if err != nil {
		return KindCapture{}, err
	}
	kc.LeftOut = append(kc.LeftOut, rows...)
	return kc, nil
}

// skillElement is the bundle element and review row of one capture. Every
// file is read once, now, through the shared rooted capture (D3-12, B3S-04:
// no link at any component, the leaf opened without blocking and checked on
// its handle); the bundle carries those bytes, so size and hash are the
// captured ones. root is the skills folder; the caller holds the skills
// mutation lock.
func skillElement(h Host, root *os.Root, c *skills.ExportCapture) (BundleElement, ItemRow, error) {
	el := ManifestElement{
		Type: ElementTypeSkill, Schema: 1, SourceID: c.Slug, Name: c.DisplayName,
		Ref: ElementTypeSkill + ":" + c.Slug,
	}
	be := BundleElement{}
	row := ItemRow{
		Ref: el.Ref, Kind: ElementTypeSkill, KindLabel: skillKindLabel, SourceID: c.Slug, Name: c.DisplayName,
		Action: RowActionExport, FileCount: len(c.Files), OpenTarget: "skills",
	}
	for _, f := range c.Files {
		p := skillPrefix + c.Slug + "/" + f.Path
		mode := int64(0o644)
		if f.Executable {
			mode = 0o755
			el.Executable = append(el.Executable, p)
		}
		limit := skills.MaxSkillFileBytes
		if f.Path == skillInstruction {
			limit = skills.MaxSkillMarkdownBytes
		}
		bf, err := CaptureFileInOpts(h, root, c.Slug+"/"+f.Path, p, mode, StableReadOptions{
			File: f.Path, MaxBytes: limit, Code: CodeSkillNotExportable, Detail: []string{"skill", c.Slug},
		})
		if err != nil {
			return BundleElement{}, ItemRow{}, skillReadRefusal(err)
		}
		el.Files = append(el.Files, p)
		el.Bytes += bf.Size
		be.Files = append(be.Files, bf)
		row.Files = append(row.Files, PlanFileEntry{Path: p, Size: bf.Size})
	}
	row.Bytes = el.Bytes
	be.Element = el
	return be, row, nil
}

// skillReadRefusal turns a refusal of the shared capture (details.check) into
// the skill's own wording (details.reason, B3S-04): a link stays link, a
// file that is not regular is special_file, a file over the limit is
// too_large, and a file that cannot be read or keeps changing is unreadable.
// Any other error (the private store, for one) is returned as is.
func skillReadRefusal(err error) error {
	var pe *PackageError
	if !errors.As(err, &pe) || pe.Code != CodeSkillNotExportable || pe.Detail["check"] == "" {
		return err
	}
	reason := skills.ExportRefusalUnreadable
	switch pe.Detail["check"] {
	case CheckLink:
		reason = skills.ExportRefusalLink
	case CheckNotRegular:
		reason = skills.ExportRefusalSpecialFile
	case CheckTooLarge:
		reason = skills.ExportRefusalTooLarge
	}
	return newErr(CodeSkillNotExportable, "skill", pe.Detail["skill"], "reason", reason, "file", pe.Detail["file"])
}

// skillCaptureErr maps a capture refusal onto the wire codes (B3S-03, B3S-04).
func skillCaptureErr(slug string, err error) error {
	var ref *skills.ExportRefusalError
	switch {
	case errors.Is(err, skills.ErrNotFound):
		return newErr(CodeSkillNotFound, "skill", slug)
	case errors.Is(err, skills.ErrSkillNotExportable):
		return newErr(CodeExportSelectionInvalid, "reason", "built_in_skill", "skill", slug)
	case errors.As(err, &ref):
		// invalid_skill (the install's own instruction check refuses it) is
		// passed through as is: the contract's reason list lacks it (BE1
		// request in the BE3 report), and no other reason is true.
		kv := []string{"skill", slug, "reason", ref.Reason}
		if ref.File != "" {
			kv = append(kv, "file", ref.File)
		}
		return newErr(CodeSkillNotExportable, kv...)
	case errors.Is(err, skills.ErrSkillChangedDuringExport):
		return newErr(CodeSkillNotExportable, "skill", slug, "reason", "unreadable")
	}
	return err
}

// skillAgentRows are the per-agent rows B3S-06: built-in skills and names not
// installed here, for each chosen agent.
func skillAgentRows(h Host, root string) ([]LeftOutItem, error) {
	sel := h.Run().Selection
	if sel == nil {
		return nil, nil
	}
	var out []LeftOutItem
	for _, id := range sel.AgentIDs {
		names, err := agentSkillNames(h, id)
		if err != nil {
			return nil, err
		}
		var builtin, missing []string
		for _, n := range names {
			u, err := resolveSkillUse(h, root, n)
			if err != nil {
				return nil, err
			}
			switch {
			case u.builtin && !slices.Contains(builtin, n):
				builtin = append(builtin, n)
			case !u.installed && !slices.Contains(missing, n):
				missing = append(missing, n)
			}
		}
		ref := ElementTypeAgent + ":" + id
		if len(builtin) > 0 {
			out = append(out, LeftOutItem{Type: LeftOutTypeSkill, Reason: skillReasonBuiltin, SourceID: id, Ref: ref, Items: builtin,
				Message: "Built-in skills are on every install and are not included: " + strings.Join(builtin, ", ") + "."})
		}
		if len(missing) > 0 {
			out = append(out, LeftOutItem{Type: LeftOutTypeSkill, Reason: skillReasonNotInstalled, SourceID: id, Ref: ref, Items: missing,
				Message: "This agent names skills that are not installed here, so they can't be included: " + strings.Join(missing, ", ") + "."})
		}
	}
	return out, nil
}

// skillPackageFiles turns an element's files into the install check's input
// and returns the instruction path's bytes size check list.
func skillPackageFiles(el ManifestElement, payload PayloadSource) ([]skills.PackageSkillFile, error) {
	prefix := skillPrefix + el.SourceID + "/"
	exec := map[string]bool{}
	for _, p := range el.Executable {
		exec[p] = true
	}
	files := make([]skills.PackageSkillFile, 0, len(el.Files))
	for _, p := range el.Files {
		rel, ok := strings.CutPrefix(p, prefix)
		if !ok || rel == "" {
			return nil, invalidSkill(el, "file_layout", p)
		}
		if safe, _ := SafePackagePath(p); !safe {
			return nil, newErr(CodeUnsafePath, "element", el.SourceID, "file", p)
		}
		size, ok := payload.Size(p)
		if !ok {
			return nil, invalidSkill(el, "missing_file", p)
		}
		if size > skillMaxFileBytes {
			return nil, invalidSkill(el, "too_large", p)
		}
		files = append(files, skills.PackageSkillFile{Path: rel, Size: size, Executable: exec[p]})
		delete(exec, p)
	}
	for p := range exec {
		return nil, invalidSkill(el, "executable", p) // names no regular file of this element
	}
	return files, nil
}

func invalidSkill(el ManifestElement, reason, file string) *PackageError {
	kv := []string{"element_type", ElementTypeSkill, "element", el.SourceID, "reason", reason}
	if file != "" {
		kv = append(kv, "file", file)
	}
	return newErr(CodeInvalidElement, kv...)
}

// readPayloadFile reads one payload file to its end (r3 I9), at most limit
// bytes.
func readPayloadFile(payload PayloadSource, p string, limit int64) ([]byte, error) {
	r, err := payload.Open(p)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("omnpkg: %s is over %d bytes", p, limit)
	}
	if _, err := io.Copy(io.Discard, r); err != nil {
		return nil, err
	}
	return raw, nil
}

// Check is the reader rule B3S-12 for one skill element.
func (skillKind) Check(el ManifestElement, m *Manifest, payload PayloadSource) error {
	if el.Schema > 1 {
		return newErr(CodeElementSchemaTooNew, "element", el.SourceID)
	}
	if !skillname.Valid(el.SourceID) {
		return invalidSkill(el, "bad_name", "")
	}
	if m != nil {
		key := skills.SkillKey(el.SourceID)
		n := 0
		for _, e := range m.Elements {
			if e.Type == ElementTypeSkill && skills.SkillKey(e.SourceID) == key {
				n++
			}
		}
		if n > 1 {
			return newErr(CodeManifestMismatch, "reason", ManifestReasonDuplicateRef, "element", el.SourceID)
		}
	}
	files, err := skillPackageFiles(el, payload)
	if err != nil {
		return err
	}
	instr := skillPrefix + el.SourceID + "/" + skillInstruction
	var instruction []byte
	if slices.Contains(el.Files, instr) {
		if instruction, err = readPayloadFile(payload, instr, 256<<10); err != nil {
			return invalidSkill(el, "too_large", instr)
		}
	}
	if err := skills.ValidatePackageSkill(el.SourceID, instruction, files); err != nil {
		var pe *skills.PackageSkillError
		if errors.As(err, &pe) {
			file := ""
			if pe.File != "" {
				file = path.Join(skillPrefix+el.SourceID, pe.File)
			}
			return invalidSkill(el, "invalid_skill", file)
		}
		return err
	}
	return nil
}

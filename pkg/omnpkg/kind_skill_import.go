package omnpkg

// kind_skill_import.go — the skill kind, import side (epic #1094 landing 1,
// slice B3, spec-b3-skills r6: D3-6 to D3-9, B3S-15 to B3S-23, B3R-01,
// B3R-02, B3R-04; base S8 E1–E3, P1–P4, U2a, U2f). Plan (allocator,
// rename, match), Write (add through the skills pipeline; merge compares
// the target token), Publish (no-op), Undo, Present and the person-undo
// ChangeChecker.
//
// Not built in this file yet: Replace (B3R-03, B3R-05, B3R-07). It needs
// ChangeRequest.ExpectGeneration, skills.CanRestore, the before-image
// pack/unpack and skills.RestoreReplacedSkill; until they exist a Replace
// decision for a skill answers not_built before anything is written.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/skills"
)

// Skill import texts (spec-b3 "UI text").
const (
	skillDetailRenamed    = "A skill with this name exists here. It is not changed."
	skillDetailUnstamped  = "This skill has no identity record here yet, so it can't be replaced. It is added as a copy."
	skillDetailMerged     = "Kept as it is. The imported agents use it."
	skillWarnKeptYours    = "skill_kept_yours"
	skillMaxSlugBytes     = 64
	skillImportActorTool  = "package-import"
	skillPartPrefix       = "skill:"
	skillTargetTokenLabel = "gen:"
)

// skillTargetToken is the target token of a live skill (D3-7):
// sha256("gen:" ‖ generation ‖ content revision); "absent" when missing.
func skillTargetToken(parts map[string]string) string {
	if len(parts) == 0 {
		return "absent"
	}
	sum := sha256.Sum256([]byte(skillTargetTokenLabel + parts[skills.SkillPartGeneration] + parts[skills.SkillPartRevision]))
	return hex.EncodeToString(sum[:])
}

func skillHistoryRoot(h Host) string { return skills.SkillHistoryRoot(skillsRoot(h)) }

func skillImportActor() skills.ChangeActor {
	return skills.ChangeActor{Kind: "person", Tool: skillImportActorTool}
}

// plannedSkill is one bundle skill during Plan.
type plannedSkill struct {
	el          ManifestElement
	files       []skills.PackageSkillFile
	instruction []byte
}

// readSkillElement checks el and reads every file to its end (r3 I9),
// hashing it, so the planned content revision is the bundle's.
func readSkillElement(k skillKind, el ManifestElement, payload PayloadSource) (plannedSkill, error) {
	if err := k.Check(el, nil, payload); err != nil {
		return plannedSkill{}, err
	}
	files, err := skillPackageFiles(el, payload)
	if err != nil {
		return plannedSkill{}, err
	}
	ps := plannedSkill{el: el}
	prefix := skillPrefix + el.SourceID + "/"
	for i, f := range files {
		raw, err := readPayloadFile(payload, prefix+f.Path, skillMaxFileBytes)
		if err != nil {
			return plannedSkill{}, err
		}
		sum := sha256.Sum256(raw)
		files[i].SHA256 = hex.EncodeToString(sum[:])
		if f.Path == skillInstruction {
			ps.instruction = raw
		}
	}
	ps.files = files
	return ps, nil
}

// skillAllocator is the slug rule D3-8.
type skillAllocator struct {
	h     Host
	taken map[string]struct{}
}

func (a *skillAllocator) free(slug string) bool {
	key := skills.SkillKey(slug)
	if _, t := a.taken[key]; t {
		return false
	}
	return !a.h.IsBuiltinSkill(slug) && !skills.IsBuiltin(slug)
}

// skillSuffixed is base with suffix, base cut to fit 64 bytes at the last
// hyphen that fits (else at the byte count), trailing hyphen removed, an
// empty base becoming "skill".
func skillSuffixed(base, suffix string) string {
	room := skillMaxSlugBytes - len(suffix)
	if len(base) > room {
		cut := base[:room]
		if i := strings.LastIndex(cut, "-"); i > 0 {
			cut = cut[:i]
		}
		base = cut
	}
	base = strings.TrimRight(base, "-")
	if base == "" {
		base = "skill"
	}
	return base + suffix
}

func (a *skillAllocator) allocate(slug string) (string, error) {
	for i := 0; i <= maxImportSuffix; i++ {
		cand := slug
		switch {
		case i == 1:
			cand = skillSuffixed(slug, "-imported")
		case i > 1:
			cand = skillSuffixed(slug, "-imported-"+strconv.Itoa(i))
		}
		if a.free(cand) {
			a.taken[skills.SkillKey(cand)] = struct{}{}
			return cand, nil
		}
	}
	return "", newErr(CodeNameSuffixExhausted, "type", ElementTypeSkill, "name", slug)
}

// liveSkillCandidates are the live, non-built-in skill folders whose key
// equals slug's (B3R-01; case twins can both exist).
func liveSkillCandidates(h Host, root, slug string) ([]ItemTargetChoice, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	key := skills.SkillKey(slug)
	var out []ItemTargetChoice
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() || strings.HasPrefix(n, ".") || skills.SkillKey(n) != key || h.IsBuiltinSkill(n) || skills.IsBuiltin(n) {
			continue
		}
		out = append(out, ItemTargetChoice{ID: n, Name: n})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (k skillKind) Plan(_ context.Context, h Host, els []ManifestElement, payload PayloadSource, _ bool) (KindPlan, error) {
	var kp KindPlan
	var planned []plannedSkill
	for _, el := range els {
		if el.Type != ElementTypeSkill {
			continue
		}
		ps, err := readSkillElement(k, el, payload)
		if err != nil {
			return KindPlan{}, err
		}
		planned = append(planned, ps)
	}
	if len(planned) == 0 {
		return kp, nil
	}
	sort.SliceStable(planned, func(i, j int) bool {
		a, b := skills.SkillKey(planned[i].el.SourceID), skills.SkillKey(planned[j].el.SourceID)
		if a != b {
			return a < b
		}
		return planned[i].el.SourceID < planned[j].el.SourceID
	})
	root := skillsRoot(h)
	taken, err := skills.TakenSkillKeys(root)
	if err != nil {
		return KindPlan{}, err
	}
	alloc := &skillAllocator{h: h, taken: taken}
	kp.Renames.Skills = map[string]string{}
	picked := map[string]string{}
	for n, ps := range planned {
		ref := ps.el.Ref
		if ref == "" {
			ref = ElementTypeSkill + ":" + ps.el.SourceID
		}
		cands, err := liveSkillCandidates(h, root, ps.el.SourceID)
		if err != nil {
			return KindPlan{}, err
		}
		m, err := matchExisting(h.Run(), ref, cands)
		if err != nil {
			return KindPlan{}, err
		}
		if m.Target != "" {
			if prev, dup := picked[m.Target]; dup {
				return KindPlan{}, newErr(CodeTargetAmbiguous, "ref", ref, "reason", TargetReasonPickedTwice, "other_ref", prev)
			}
			picked[m.Target] = ref
		}
		it := JournalItem{Ref: ref, Kind: ElementTypeSkill, Action: m.Action, State: ItemStatePlanned, Phase: PhaseBeforeAgents,
			Receipts: "skill-" + strconv.Itoa(n+1)}
		row := ItemRow{Ref: ref, Kind: ElementTypeSkill, KindLabel: skillKindLabel, SourceID: ps.el.SourceID, Name: ps.el.Name,
			Action: m.Action, OpenTarget: "skills", TargetChoices: m.Choices, Bytes: ps.el.Bytes, FileCount: len(ps.files)}
		var detail string
		if m.Action != ItemActionAdd {
			parts, err := skills.SkillParts(root, skills.SkillHistoryRoot(root), m.Target)
			if err != nil {
				return KindPlan{}, err
			}
			gen := parts[skills.SkillPartGeneration]
			switch {
			case m.Action == ItemActionReplace && gen == "":
				m.Action, m.Target, detail = ItemActionAdd, "", skillDetailUnstamped // B3R-02
			case m.Action == ItemActionReplace:
				return KindPlan{}, newErr(CodeNotBuilt, "type", ElementTypeSkill, "action", ItemActionReplace)
			default: // merge (B3R-04)
				it.Identity, it.TargetRevision, it.Target = gen, skillTargetToken(parts), m.Target
				row.TargetID, row.TargetName, row.ProposedName = m.Target, m.Target, m.Target
				row.Details = []string{skillDetailMerged}
				if skills.PackageRevision(ps.files) != parts[skills.SkillPartRevision] {
					kp.Warnings = append(kp.Warnings, Warning{Code: skillWarnKeptYours, Ref: ref, Items: []string{m.Target}})
				}
			}
			it.Action, row.Action = m.Action, m.Action
		}
		if m.Action == ItemActionAdd {
			final, err := alloc.allocate(ps.el.SourceID)
			if err != nil {
				return KindPlan{}, err
			}
			files := ps.files
			if final != ps.el.SourceID {
				renamed, err := skills.RenameForImport(ps.instruction, final)
				if err != nil {
					return KindPlan{}, newErr(CodeElementNotCreatable, "type", ElementTypeSkill, "element", ps.el.SourceID, "reason", CreateReasonNameNotRewritable)
				}
				files = withInstruction(files, renamed)
			}
			it.Target, it.Identity, it.Fingerprint = final, skills.NewImportGeneration(), skills.PackageRevision(files)
			row.ProposedName, row.Renamed = final, final != ps.el.SourceID
			if row.Renamed {
				row.Details = append(row.Details, skillDetailRenamed)
				kp.Warnings = append(kp.Warnings, Warning{Code: WarnSkillRenamed, Ref: ref, Items: []string{ps.el.SourceID, final}})
			}
			if detail != "" {
				row.Details = append(row.Details, detail)
			}
		}
		kp.Renames.Skills[skills.SkillKey(ps.el.SourceID)] = it.Target
		kp.Items = append(kp.Items, it)
		kp.Rows = append(kp.Rows, row)
	}
	return kp, nil
}

// withInstruction replaces SKILL.md's size and hash with instruction's.
func withInstruction(files []skills.PackageSkillFile, instruction []byte) []skills.PackageSkillFile {
	out := append([]skills.PackageSkillFile(nil), files...)
	sum := sha256.Sum256(instruction)
	for i := range out {
		if out[i].Path == skillInstruction {
			out[i].Size, out[i].SHA256 = int64(len(instruction)), hex.EncodeToString(sum[:])
		}
	}
	return out
}

func (skillKind) Publish(context.Context, Host, *JournalItem) error { return nil }

// Write is one skill step (B3S-18): an add installs through the pipeline,
// a merge compares the target token and writes nothing (B3R-04).
func (k skillKind) Write(_ context.Context, h Host, it *JournalItem, payload PayloadSource) error {
	switch it.Action {
	case ItemActionAdd:
		return k.writeAdd(h, it, payload)
	case ItemActionMerge:
		parts, err := skills.SkillParts(skillsRoot(h), skillHistoryRoot(h), it.Target)
		if err != nil {
			return err
		}
		if skillTargetToken(parts) != it.TargetRevision {
			it.State = ItemStateRefused
			_ = h.Checkpoint(it) // best effort: a refused step owns nothing either way
			return newErr(CodeTargetChanged, "target", it.Target)
		}
		it.State = ItemStateUnchanged
		return h.Checkpoint(it)
	}
	return newErr(CodeNotBuilt, "type", ElementTypeSkill, "action", it.Action)
}

func (skillKind) writeAdd(h Host, it *JournalItem, payload PayloadSource) error {
	sid := strings.TrimPrefix(it.Ref, ElementTypeSkill+":")
	staged, err := stageSkill(h, sid, it.Target, payload)
	if staged != "" {
		defer os.RemoveAll(staged)
	}
	if err != nil {
		return err // nothing written: the item stays planned
	}
	it.State = ItemStateApplying
	if cerr := h.Checkpoint(it); cerr != nil {
		return cerr
	}
	out, err := skills.ApplyChange(skillsRoot(h), skills.ChangeRequest{
		Kind: skills.KindInstall, Slug: it.Target, StagedDir: staged,
		Expect: skills.Expectation{Absent: true}, Actor: skillImportActor(), Generation: it.Identity,
	})
	switch {
	case err == nil, errors.Is(err, skills.ErrSkillPartiallySaved):
		// E1: the call says it wrote (a partial save keeps the folder live).
		it.State, it.WrittenFingerprint = ItemStateWritten, out.Revision
		if cpErr := h.Checkpoint(it); cpErr != nil {
			return cpErr
		}
		if err != nil {
			return fmt.Errorf("omnpkg: skill %s: %w", it.Target, err)
		}
		return nil
	case out.PersistenceStatus == skills.PersistenceNone:
		// E2: a typed refusal with nothing written.
		it.State = ItemStateRefused
		_ = h.Checkpoint(it)
		var ce *skills.ChangeError
		reason := "refused"
		if errors.As(err, &ce) {
			reason = ce.Text
		}
		return newErr(CodeElementNotCreatable, "type", ElementTypeSkill, "element", sid, "reason", reason)
	}
	// E3: the outcome is unknown; the item stays applying (owned only through
	// its generation marker, P2).
	return fmt.Errorf("omnpkg: install skill %s: %w", it.Target, err)
}

// stageSkill writes the bundle's files of skill sid into a fresh private
// folder (0700; files 0644, or 0755 for the element's executable paths)
// with SKILL.md's name rewritten to target when renamed (D3-6, D3-9).
func stageSkill(h Host, sid, target string, payload PayloadSource) (string, error) {
	parent := filepath.Join(h.Home(), "backups", ".staging")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(parent, "skill-import-")
	if err != nil {
		return "", err
	}
	prefix := skillPrefix + sid + "/"
	execList, err := payloadElementExecutables(payload, sid)
	if err != nil {
		return dir, err
	}
	exec := map[string]bool{}
	for _, p := range execList {
		exec[p] = true
	}
	for _, p := range payload.Paths() {
		rel, ok := strings.CutPrefix(p, prefix)
		if !ok {
			continue
		}
		if ok, _ := SafePackagePath(p); !ok {
			return dir, newErr(CodeUnsafePath, "file", p)
		}
		raw, err := readPayloadFile(payload, p, skillMaxFileBytes)
		if err != nil {
			return dir, err
		}
		if rel == skillInstruction && target != sid {
			if raw, err = skills.RenameForImport(raw, target); err != nil {
				return dir, newErr(CodeElementNotCreatable, "type", ElementTypeSkill, "element", sid, "reason", CreateReasonNameNotRewritable)
			}
		}
		dst := filepath.Join(dir, filepath.FromSlash(path.Clean(rel)))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return dir, err
		}
		mode := os.FileMode(0o644)
		if exec[p] {
			mode = 0o755
		}
		if err := os.WriteFile(dst, raw, mode); err != nil {
			return dir, err
		}
		if err := os.Chmod(dst, mode); err != nil {
			return dir, err
		}
	}
	return dir, nil
}

// ElementExecutables is what Write needs from the payload to stage a skill
// with its executable bits (D3-6, grill F06): the manifest element's
// executable paths. Write receives only the item and the payload, so the
// payload must answer it (BE1/BE2 request in the BE3 report). Without it the
// step refuses before writing anything, never installing a skill whose
// scripts silently lost their executable bit.
type ElementExecutables interface {
	Executables(elementType, sourceID string) ([]string, bool)
}

var errNoExecutableList = errors.New("omnpkg: the payload gives no executable list for this skill")

func payloadElementExecutables(payload PayloadSource, sid string) ([]string, error) {
	x, ok := payload.(ElementExecutables)
	if !ok {
		return nil, errNoExecutableList
	}
	paths, known := x.Executables(ElementTypeSkill, sid)
	if !known {
		return nil, errNoExecutableList
	}
	return paths, nil
}

// skillGuard turns the run's person-undo guard into the skills store's
// callback (U2a, U2f): inside the skills lock, CheckUndoParts over this
// skill's parts, then every part marked absent, before the delete.
func skillGuard(g *UndoGuard, slug string) func(map[string]string) error {
	if g == nil {
		return nil
	}
	prefix := skillPartPrefix + slug + "/"
	return func(live map[string]string) error {
		parts := UndoParts{}
		for k, v := range live {
			parts[prefix+k] = v
		}
		if err := CheckUndoParts(g.Approved, g.Marks, parts, []string{prefix}); err != nil {
			return err
		}
		ends := map[string]string{}
		for p := range parts {
			ends[p] = UndoEndAbsent
		}
		for p := range g.Approved {
			if strings.HasPrefix(p, prefix) {
				ends[p] = UndoEndAbsent
			}
		}
		if len(ends) == 0 {
			return nil
		}
		return g.Mark(ends)
	}
}

// grantRemover is the delete's best-effort grant editor over the Host.
type grantRemover struct{ h Host }

func (g grantRemover) RemoveGrant(name string) error {
	res, err := g.h.RemoveSkillGrants(name)
	if err == nil && res.Persistence != PersistenceDone {
		err = fmt.Errorf("omnpkg: skill grants of %s not saved", name)
	}
	return err
}

// Undo is the one undo of a skill item (B3S-21): an owned add (written, or
// applying with its generation live, P1/P2) is removed through the
// pipeline's delete when the live generation still equals Identity; a
// different generation is not the import's and is left alone (U3). Merge
// items are unchanged and own nothing.
func (skillKind) Undo(_ context.Context, h Host, it JournalItem) error {
	if it.Action != ItemActionAdd {
		if it.Action == ItemActionReplace && it.State == ItemStateApplying {
			it.State, it.KeptReason = ItemStateKept, UndoKeptUnverifiedItem
			return h.Checkpoint(&it)
		}
		return nil // merge and unwritten replace: nothing to undo
	}
	switch it.State {
	case ItemStateWritten, ItemStatePublished, ItemStateApplying:
	default:
		return nil
	}
	if it.Identity == "" {
		return fmt.Errorf("omnpkg: skill item %s has no generation", it.Ref)
	}
	res, err := skills.RemoveImportedSkill(skillsRoot(h), skillHistoryRoot(h), it.Target, it.Identity,
		skillImportActor(), grantRemover{h: h}, skillGuard(h.Run().Guard, it.Target))
	if err != nil {
		return err
	}
	_ = res // Removed false: absent or another generation, not the import's (U3)
	it.State = ItemStateUndone
	return h.Checkpoint(&it)
}

// Present: the step is complete (B3S-23, base I5): an add written with its
// folder live at Identity; a merge unchanged with its target still there
// (at Identity when it has one).
func (skillKind) Present(_ context.Context, h Host, it JournalItem) (bool, error) {
	switch {
	case it.State == ItemStateUnchanged && it.Action == ItemActionMerge,
		(it.State == ItemStateWritten || it.State == ItemStatePublished) && it.Action == ItemActionAdd:
	default:
		return false, nil
	}
	live, gen, err := skills.ImportedSkillLive(skillsRoot(h), skillHistoryRoot(h), it.Target)
	if err != nil || !live {
		return false, err
	}
	return it.Identity == "" || gen == it.Identity, nil
}

// Changed is the person-undo check (B3S-21b): the skill's parts, changed
// when the folder is gone, its generation differs from Identity or its
// content revision from WrittenFingerprint.
func (skillKind) Changed(_ context.Context, h Host, it JournalItem) (bool, string, UndoParts, error) {
	live, err := skills.SkillParts(skillsRoot(h), skillHistoryRoot(h), it.Target)
	if err != nil {
		return true, "The skill could not be read.", nil, err
	}
	parts := UndoParts{}
	prefix := skillPartPrefix + it.Target + "/"
	for k, v := range live {
		parts[prefix+k] = v
	}
	switch {
	case len(live) == 0:
		return true, "The skill was deleted after the import.", parts, nil
	case live[skills.SkillPartGeneration] != it.Identity:
		return true, "The skill was deleted and made again after the import.", parts, nil
	case live[skills.SkillPartRevision] != it.WrittenFingerprint:
		return true, "The skill was changed after the import.", parts, nil
	}
	return false, "", parts, nil
}

var _ ChangeChecker = skillKind{}

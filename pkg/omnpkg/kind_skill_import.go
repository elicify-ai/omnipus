package omnpkg

// kind_skill_import.go — the skill kind, import side (epic #1094 landing 1,
// slice B3, spec-b3-skills r6: D3-6 to D3-9, B3S-15 to B3S-23, B3R-01,
// B3R-02, B3R-04; base S8 E1–E3, P1–P4, U2a, U2f). Plan (allocator,
// rename, match), Write (add through the skills pipeline; merge compares
// the target token), Publish (no-op), Undo, Present and the person-undo
// ChangeChecker. Replace (B3R-03, B3R-05, B3R-07, D3-13; spec-b8 D8-6,
// D8-8, D8-11, D8-18, D-B3-1 to D-B3-5): Plan offers it only for a stamped
// target the restore path can put back; Write captures a before-image, then
// installs with the captured revision and generation; Undo restores it.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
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

// Replace texts and names (B3R-07, D-B3-3 spec-b8 screen text "Row, skill
// not restorable"; D3-13 before-image file).
const (
	skillDetailUnrestorable = "The current version of this skill can't be put back automatically, so it can't be replaced. It is added as a copy."
	skillBeforeSuffix       = ".before"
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
				restorable, err := skillRestorable(root, m.Target) // B3R-07, D-B3-3
				if err != nil {
					return KindPlan{}, err
				}
				if !restorable {
					m.Action, m.Target, detail = ItemActionAdd, "", skillDetailUnrestorable
					break
				}
				// D3-9: the installed SKILL.md names the target slug's exact case.
				files := ps.files
				if m.Target != ps.el.SourceID {
					renamed, err := skills.RenameForImport(ps.instruction, m.Target)
					if err != nil {
						return KindPlan{}, newErr(CodeElementNotCreatable, "type", ElementTypeSkill, "element", ps.el.SourceID, "reason", CreateReasonNameNotRewritable)
					}
					files = withInstruction(files, renamed)
				}
				it.Identity, it.TargetRevision, it.Target, it.Fingerprint = gen, skillTargetToken(parts), m.Target, skills.PackageRevision(files)
				row.TargetID, row.TargetName, row.ProposedName = m.Target, m.Target, m.Target
			default: // merge (B3R-04)
				it.Identity, it.TargetRevision, it.Target = gen, skillTargetToken(parts), m.Target
				row.TargetID, row.TargetName, row.ProposedName = m.Target, m.Target, m.Target
				row.Details = []string{skillDetailMerged}
				if skills.PackageRevision(ps.files) != parts[skills.SkillPartRevision] {
					kp.Warnings = append(kp.Warnings, Warning{Code: skillWarnKeptYours, Ref: ref, Items: []string{m.Target},
						Message: skillKeptYoursMessage(m.Target)})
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
				kp.Warnings = append(kp.Warnings, Warning{Code: WarnSkillRenamed, Ref: ref, Items: []string{ps.el.SourceID, final},
					Message: skillRenamedMessage(ps.el.SourceID, final)})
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

// skillRestorable is the Plan side of B3R-07: false when the restore path
// could not put the live skill back (a *skills.RestoreCheckError); any other
// failure to read it is returned.
func skillRestorable(root, slug string) (bool, error) {
	err := skills.CanRestore(root, slug)
	var rce *skills.RestoreCheckError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &rce):
		return false, nil
	}
	return false, err
}

// Write is one skill step (B3S-18): an add installs through the pipeline,
// a replace installs over the target after its before-image (B3R-03), a
// merge compares the target token and writes nothing (B3R-04).
func (k skillKind) Write(_ context.Context, h Host, it *JournalItem, payload PayloadSource) error {
	switch it.Action {
	case ItemActionAdd:
		return k.writeAdd(h, it, payload)
	case ItemActionReplace:
		return k.writeReplace(h, it, payload)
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
	return skillWriteOutcome(h, it, sid, out, err)
}

// skillWriteOutcome records what the pipeline call returned (B3S-18a, E1–E3).
func skillWriteOutcome(h Host, it *JournalItem, sid string, out skills.PublishOutcome, err error) error {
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
		// E2: a typed refusal with nothing written; a revision or generation
		// precondition conflict is target_changed (B3R-03 step 4).
		it.State = ItemStateRefused
		_ = h.Checkpoint(it)
		if errors.Is(err, skills.ErrSkillChanged) {
			return newErr(CodeTargetChanged, "target", it.Target)
		}
		var ce *skills.ChangeError
		reason := "refused"
		if errors.As(err, &ce) {
			reason = ce.Text
		}
		return newErr(CodeElementNotCreatable, "type", ElementTypeSkill, "element", sid, "reason", reason)
	}
	// E3: the outcome is unknown; the item stays applying (an add is owned
	// only through its generation marker, P2; a replace is kept and listed).
	return fmt.Errorf("omnpkg: install skill %s: %w", it.Target, err)
}

// skillBeforeName is the private before-image file of a Replace item
// (D3-13): skill-<n>.before, after the item's receipts name.
func skillBeforeName(it *JournalItem) string { return it.Receipts + skillBeforeSuffix }

// Scratch folder prefixes inside Run().Private (CA rulings 153, 154). They
// start with "scratch-" so no receipt or before-image name ("skill-<n>...")
// can match them in a List.
const (
	skillScratchBefore = "scratch-skill-before-"
	skillScratchImport = "scratch-skill-import-"
)

// skillScratch makes a fresh 0700 folder inside the run's private folder
// (Run().Private.TempDir, CA rulings 153, 154): the staging sweep never
// deletes it while the import is live. The caller removes it after use; a
// folder left by a crash goes with the private folder.
func skillScratch(h Host, prefix string) (string, error) {
	run := h.Run()
	if run == nil || run.Private == nil {
		return "", errors.New("omnpkg: skill scratch: the run has no private folder")
	}
	return run.Private.TempDir(prefix)
}

// writeReplace is B3R-03's four steps: (1) capture under one skills lock
// hold (target token, no-op check, restore admission, the before-image
// file), then the restore path again on the unpacked before-image; (2)
// Before and applying checkpointed; (3) ApplyChange with the captured
// revision and generation; (4) the outcome by B3S-18a.
func (skillKind) writeReplace(h Host, it *JournalItem, payload PayloadSource) error {
	sid := strings.TrimPrefix(it.Ref, ElementTypeSkill+":")
	staged, err := stageSkill(h, sid, it.Target, payload)
	if staged != "" {
		defer os.RemoveAll(staged)
	}
	if err != nil {
		return err // nothing written: the item stays planned
	}
	run := h.Run()
	name := skillBeforeName(it)
	capt, err := skills.CaptureForReplace(skillsRoot(h), skillHistoryRoot(h), it.Target,
		func(gen, rev string) (bool, error) {
			live := map[string]string{skills.SkillPartGeneration: gen, skills.SkillPartRevision: rev}
			if skillTargetToken(live) != it.TargetRevision {
				return false, skills.ErrReplaceTargetChanged
			}
			return rev != it.Fingerprint, nil // equal content: a no-op replace
		},
		func() (io.WriteCloser, error) { return run.Private.Create(name) })
	var rce *skills.RestoreCheckError
	switch {
	case errors.Is(err, skills.ErrReplaceTargetChanged), errors.As(err, &rce):
		return newErr(CodeTargetChanged, "target", it.Target) // nothing written: the item stays planned
	case err != nil:
		return err // e.g. a failed private write: nothing written, the item stays planned
	case !capt.Captured:
		it.State = ItemStateUnchanged // no before-image, no inverse (B3S-23)
		return h.Checkpoint(it)
	}
	if cerr := checkSkillBeforeImage(h, name, it.Target, capt.Generation); cerr != nil {
		return cerr
	}
	it.Before, it.State = name, ItemStateApplying
	if cerr := h.Checkpoint(it); cerr != nil {
		return cerr
	}
	out, err := skills.ApplyChange(skillsRoot(h), skills.ChangeRequest{
		Kind: skills.KindInstallReplace, Slug: it.Target, StagedDir: staged,
		Expect: skills.Expectation{Revision: capt.Revision}, ExpectGeneration: capt.Generation,
		ReplaceLocalChanges: true, Actor: skillImportActor(),
	})
	return skillWriteOutcome(h, it, sid, out, err)
}

// checkSkillBeforeImage reopens the before-image just written, unpacks it
// into scratch and runs the restore admission on it (B3R-07: a skill that
// could not be put back is never replaced): a failed admission is
// target_changed, an unreadable file a step failure; nothing is written
// either way.
func checkSkillBeforeImage(h Host, name, slug, generation string) error {
	dir, meta, cleanup, err := unpackSkillBeforeImage(h, name, slug)
	defer cleanup()
	if err != nil {
		return err
	}
	if meta.Generation != generation {
		return fmt.Errorf("omnpkg: skill %s: the before-image records another generation", slug)
	}
	cerr := skills.CanRestore(filepath.Dir(dir), slug)
	var rce *skills.RestoreCheckError
	if errors.As(cerr, &rce) {
		return newErr(CodeTargetChanged, "target", slug)
	}
	return cerr
}

// unpackSkillBeforeImage opens the private file name and unpacks it into a
// fresh scratch folder <scratch>/<slug>; cleanup removes the scratch.
func unpackSkillBeforeImage(h Host, name, slug string) (string, skills.BeforeImageMeta, func(), error) {
	cleanup := func() {}
	r, err := h.Run().Private.Open(name)
	if err != nil {
		return "", skills.BeforeImageMeta{}, cleanup, err
	}
	defer r.Close()
	scratch, err := skillScratch(h, skillScratchBefore)
	if err != nil {
		return "", skills.BeforeImageMeta{}, cleanup, err
	}
	cleanup = func() { _ = os.RemoveAll(scratch) }
	dir := filepath.Join(scratch, slug)
	meta, err := skills.UnpackBeforeImage(r, dir)
	return dir, meta, cleanup, err
}

// stageSkill writes the bundle's files of skill sid into a fresh private
// folder (0700; files 0644, or 0755 for the element's executable paths)
// with SKILL.md's name rewritten to target when renamed (D3-6, D3-9).
func stageSkill(h Host, sid, target string, payload PayloadSource) (string, error) {
	dir, err := skillScratch(h, skillScratchImport)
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

// executableLister is what Write needs from the payload to stage a skill
// with its executable bits (D3-6, grill F06): the manifest element's
// executable paths. Write receives only the item and the payload, so the
// payload must answer it (BE1/BE2 request in the BE3 report). Without it the
// step refuses before writing anything, never installing a skill whose
// scripts silently lost their executable bit.
type executableLister interface {
	Executables(elementType, sourceID string) ([]string, bool)
}

var errNoExecutableList = errors.New("omnpkg: the payload gives no executable list for this skill")

func payloadElementExecutables(payload PayloadSource, sid string) ([]string, error) {
	x, ok := payload.(executableLister)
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
// different generation is not the import's and is left alone (U3). A
// replace item is restored from its before-image (B3R-05). Merge items are
// unchanged and own nothing.
func (skillKind) Undo(_ context.Context, h Host, it JournalItem) error {
	if it.Action == ItemActionReplace {
		return undoSkillReplace(h, it)
	}
	if it.Action != ItemActionAdd {
		return nil // merge: nothing to undo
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

// undoSkillReplace is the undo of a replace item (B3R-05, D8-8, D8-11):
// owned only in state written (P1); applying is kept and listed as
// unverified, the before-image unused (P2, L-O); every other state is not
// owned. An owned item is restored from its before-image inside one skills
// lock hold, with the person-undo guard when the run has one.
func undoSkillReplace(h Host, it JournalItem) error {
	switch it.State {
	case ItemStateWritten, ItemStatePublished:
	case ItemStateApplying:
		it.State, it.KeptReason = ItemStateKept, UndoKeptUnverifiedItem
		return h.Checkpoint(&it)
	default:
		return nil // planned, refused, unchanged, kept, undone: not owned (P3)
	}
	if it.Before == "" || it.Identity == "" {
		return fmt.Errorf("omnpkg: before_image_missing:%s", it.Ref)
	}
	dir, meta, cleanup, err := unpackSkillBeforeImage(h, it.Before, it.Target)
	defer cleanup()
	if err != nil {
		return fmt.Errorf("omnpkg: before_image_missing:%s: %w", it.Ref, err)
	}
	if meta.Generation != it.Identity {
		return fmt.Errorf("omnpkg: before_image_missing:%s: the before-image records another generation", it.Ref)
	}
	if _, rerr := skills.RestoreReplacedSkill(skillsRoot(h), skillHistoryRoot(h), it.Target, it.Identity, dir,
		skillImportActor(), skillReplaceGuard(h.Run().Guard, it.Target)); rerr != nil {
		return rerr
	}
	it.State = ItemStateUndone
	return h.Checkpoint(&it)
}

// skillReplaceGuard turns the run's person-undo guard into the restore's
// callback (B3R-05, U2a, U2f): inside the skills lock, a missing folder is
// changed (kept, never re-created under person undo); otherwise
// CheckUndoParts over this skill's parts, then the marks: each file part
// and #revision end at the before-image's hash, a file the before-image
// lacks ends absent, #generation is not changed and not marked.
func skillReplaceGuard(g *UndoGuard, slug string) func(live, image map[string]string) error {
	if g == nil {
		return nil
	}
	prefix := skillPartPrefix + slug + "/"
	return func(live, image map[string]string) error {
		if len(live) == 0 {
			return &PartChangedError{Part: prefix + skills.SkillPartGeneration}
		}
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
		for k, v := range image {
			ends[prefix+k] = v
		}
		delete(ends, prefix+skills.SkillPartGeneration)
		return g.Mark(ends)
	}
}

// Present: the step is complete (base I5, spec-b8 D8-18, D-B3-5): an add
// written with its folder live at Identity; a replace written with the
// folder at Identity still holding WrittenFingerprint; a merge or a no-op
// replace unchanged with its target still there (at Identity when it has
// one).
func (skillKind) Present(_ context.Context, h Host, it JournalItem) (bool, error) {
	if it.Action == ItemActionReplace && (it.State == ItemStateWritten || it.State == ItemStatePublished) {
		live, err := skills.SkillParts(skillsRoot(h), skillHistoryRoot(h), it.Target)
		if err != nil || len(live) == 0 {
			return false, err
		}
		return live[skills.SkillPartGeneration] == it.Identity && live[skills.SkillPartRevision] == it.WrittenFingerprint, nil
	}
	switch {
	case it.State == ItemStateUnchanged && (it.Action == ItemActionMerge || it.Action == ItemActionReplace),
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

// skillRenamedMessage is the text of skill_renamed (CA ruling 191 item 1).
func skillRenamedMessage(name, final string) string {
	return "A skill named \"" + name + "\" is already installed here, so this one is added as \"" + final +
		"\". The imported agents use \"" + final + "\"."
}

// skillKeptYoursMessage is the text of skill_kept_yours (CA ruling 191 item 1).
func skillKeptYoursMessage(name string) string {
	return "The skill \"" + name + "\" installed here differs from the one in the package. It is kept as it is, " +
		"and the imported agents use it."
}

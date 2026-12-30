package skills

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/agenthome"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

// Recognised project-skills directory names (ADR-072 D6, FR-036/FR-037): a
// mount's own ".claude/skills/" and ".omnipus/skills/", each holding
// "<slug>/SKILL.md". No other location or heuristic counts — specifically no
// ".git" presence check and no content sniffing (FR-037, FR-038). Ours wins a
// same-slug clash between the two (D6: "ours winning a slug clash, consistent
// with the existing shelf precedence").
const (
	omnipusProjectSkillsDir = ".omnipus/skills"
	claudeProjectSkillsDir  = ".claude/skills"
)

// projectSkillsDirs is iterated in this fixed order so that, on a same-slug
// clash between the two recognised directories within one mount, the first
// match (.omnipus/skills) is kept and the second is recorded as a collision
// rather than silently overwriting it (D6, Dataset C row 3).
var projectSkillsDirs = []string{omnipusProjectSkillsDir, claudeProjectSkillsDir}

// ProjectMount is the narrow view of a workspace mount that project-skill
// discovery needs: its operator-chosen name (stable, unique within a
// workspace per workspace.ErrMountNameCollision, and the ordering key for
// FR-029/D4.2) and its root directory. Deliberately independent of
// pkg/workspace.Mount so this package's shelf-resolution model has no import
// dependency on it and is testable on its own.
type ProjectMount struct {
	Name string
	Root string
	Home string
}

// ProjectSkill is a skill discovered under a mount's own recognised skills
// directory (ADR-072 D6, shelf 1 of D4.1's table). It embeds SkillInfo so it
// composes with the rest of this package's skill-info-shaped APIs, and
// additionally names the mount it came from — required to explain a
// cross-mount collision (D4.2) and to confine an authoring write to the
// owning mount (D6.1, a later phase's concern).
type ProjectSkill struct {
	SkillInfo
	MountName string
	MountRoot string
	home      string
}

// ProjectShelf is a workspace's already-merged project shelf (D4.1 rank 1):
// every project skill visible to any agent acting in that workspace, keyed by
// case-folded slug. Build one with MergeProjectSkills.
type ProjectShelf map[string]ProjectSkill

// CollisionLocation names one of the competing locations behind a recorded
// slug collision (D4.2: "the collision is logged with both paths").
type CollisionLocation struct {
	// Description is a short human-readable label for where this competitor
	// came from, e.g. "mount alpha" or ".omnipus/skills".
	Description string
	Path        string
}

// SlugCollision records a project-skill slug that resolved ambiguously —
// either between the two recognised directories inside one mount, or between
// two mounts on the same workspace — so the resolution is auditable rather
// than silently picked (D4.2: "log/record the collision, don't silently pick
// one"; D6.1.1's "audit the doorway" principle applied to discovery).
type SlugCollision struct {
	Slug string
	// WinnerDescription names the competitor that was kept, matching one of
	// Locations' Description values.
	WinnerDescription string
	Locations         []CollisionLocation
}

// DiscoverProjectSkills scans a single mount for project skills under its
// recognised skills directories (D6, FR-036..038). No other project-detection
// heuristic is applied — specifically no ".git" check and no file-content
// sniffing; a skill's existence is decided solely by
// "<recognised-dir>/<slug>/SKILL.md" being present.
//
// Discovery and load use the same mount and home boundaries.
func DiscoverProjectSkills(mountName, mountRoot string) ([]ProjectSkill, []SlugCollision) {
	found, collisions, _ := discoverProjectSkills(ProjectMount{Name: mountName, Root: mountRoot}, projectScan{})
	return found, collisions
}

type projectScan struct {
	requestedSlug string
	strict        bool
	linked        map[string]struct{}
}

// discoverProjectSkills is DiscoverProjectSkills that also reports whether the
// mount could be inspected completely: a non-nil error means the mount root,
// a recognised skills folder or a candidate skill could not be resolved or
// read. A missing recognised folder or candidate is a complete answer.

func discoverProjectSkills(mount ProjectMount, scan projectScan) ([]ProjectSkill, []SlugCollision, error) {
	requestedSlug := scan.requestedSlug
	mountName := mount.Name
	mountRoot := filepath.Clean(mount.Root)
	if mount.Home == "" {
		mount.Home = agenthome.OmnipusHome()
	}
	_, err := fspolicy.ReadConfinedDir(mountRoot, ".", &mount.Home)
	if errors.Is(err, fspolicy.ErrInsideHome) && !scan.strict && requestedSlug == "" && scan.linked == nil {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("mount %q: project folder unavailable: %w", mountName, err)
	}
	found := make(map[string]ProjectSkill) // slug (case-folded) -> winning skill
	wonBy := make(map[string]string)       // slug (case-folded) -> winning dir's description
	var collisions []SlugCollision
	var incomplete error

	for _, dirRel := range projectSkillsDirs {
		dirPath := filepath.Join(mountRoot, filepath.FromSlash(dirRel))
		entries, readErr := fspolicy.ReadConfinedDir(mountRoot, filepath.FromSlash(dirRel), &mount.Home)
		if readErr != nil {
			if errors.Is(readErr, fspolicy.ErrInsideHome) ||
				(errors.Is(readErr, fspolicy.ErrUnsafePath) && !scan.strict && requestedSlug == "" && scan.linked == nil) {
				continue
			}
			if errors.Is(readErr, fspolicy.ErrRefused) {
				incomplete = errors.Join(incomplete, readErr)
			} else if !errors.Is(readErr, os.ErrNotExist) {
				slog.Warn("skills: failed to read project skills directory",
					"mount", mountName, "dir", dirPath, "error", readErr)
				incomplete = errors.Join(incomplete, fmt.Errorf("mount %q: %s: %w", mountName, dirRel, readErr))
			}
			continue
		}

		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			slug := entry.Name()
			// A named lookup needs complete directory discovery, but not the
			// contents of unrelated skills. Keep target failures and collisions
			// visible without letting an unreadable sibling poison this read.
			if requestedSlug != "" && !strings.EqualFold(slug, requestedSlug) {
				continue
			}
			if entry.Type()&os.ModeSymlink != 0 {
				slog.Warn("skills: skipping linked project skill entry",
					"mount", mountName, "dir", dirPath, "entry", slug)
				continue
			}
			if !entry.IsDir() {
				continue
			}
			skillFile := filepath.Join(dirPath, slug, "SKILL.md")
			info := SkillInfo{
				ID:     slug,
				Name:   slug,
				Path:   skillFile,
				Source: string(ShelfProject),
			}
			content, metadataErr := readProjectInstruction("metadata", mountRoot, skillFile, mount.Home)
			if errors.Is(metadataErr, os.ErrNotExist) {
				continue
			}
			if errors.Is(metadataErr, fspolicy.ErrInsideHome) {
				continue
			}
			if errors.Is(metadataErr, fspolicy.ErrUnsafePath) && !scan.strict && requestedSlug == "" {
				if scan.linked != nil {
					scan.linked[strings.ToLower(slug)] = struct{}{}
				}
				continue
			}
			if errors.Is(metadataErr, fspolicy.ErrRefused) {
				incomplete = errors.Join(incomplete, metadataErr)
				continue
			}
			if metadataErr != nil {
				incomplete = errors.Join(incomplete,
					fmt.Errorf("mount %q: %s/%s/SKILL.md: %w", mountName, dirRel, slug, metadataErr))
				continue
			}
			if meta := (&SkillsLoader{}).parseSkillMetadata(skillFile, content); meta != nil {
				info.Description = meta.Description
				if meta.Name != "" {
					info.Name = meta.Name
				}
				info.Author = meta.Author
				info.Version = meta.Version
				info.ArgumentHint = meta.ArgumentHint
			}
			if validateErr := info.validate(); validateErr != nil {
				slog.Warn("skills: invalid project skill; skipped",
					"mount", mountName, "slug", slug, "error", validateErr)
				continue
			}

			key := strings.ToLower(slug)
			if existing, already := found[key]; already {
				collisions = append(collisions, SlugCollision{
					Slug:              slug,
					WinnerDescription: wonBy[key],
					Locations: []CollisionLocation{
						{Description: wonBy[key], Path: existing.Path},
						{Description: dirRel, Path: skillFile},
					},
				})
				slog.Warn("skills: project skill slug collision within mount; earlier recognised directory wins",
					"mount", mountName, "slug", slug, "winner", wonBy[key], "loser", dirRel)
				continue
			}
			found[key] = ProjectSkill{SkillInfo: info, MountName: mountName, MountRoot: mountRoot, home: mount.Home}
			wonBy[key] = dirRel
		}
	}

	if len(found) == 0 {
		return nil, collisions, incomplete
	}
	out := make([]ProjectSkill, 0, len(found))
	for _, ps := range found {
		out = append(out, ps)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, collisions, incomplete
}

func readProjectInstruction(op, root, path, home string) ([]byte, error) {
	if root == "" || home == "" {
		return nil, errors.New("missing project skill mount root or home")
	}
	name, err := filepath.Rel(root, path)
	if err != nil {
		return nil, err
	}
	if !filepath.IsLocal(name) {
		return nil, errors.New("project skill outside mount")
	}
	probeOpen(op, path)
	content, err := fspolicy.ReadConfinedFile(root, name, MaxSkillMarkdownBytes, &home)
	if err == nil {
		err = checkProjectInstruction(filepath.Dir(path))
		if errors.Is(err, fspolicy.ErrUnsafePath) {
			logger.WarnCF("fspolicy", "Text read declined", map[string]any{
				"path": path, "reason": fspolicy.ErrUnsafePath.Error(),
			})
		}
	}
	return finishInstruction(path, filepath.Base(path), content, err)
}

func checkProjectInstruction(dir string) error {
	ref, err := resolveInstructionOnDisk(dir)
	if err != nil || ref.state == instructionRegular {
		return err
	}
	if ref.state != instructionLinked || slices.Contains(strings.Split(filepath.ToSlash(ref.target), "/"), "..") {
		return fspolicy.ErrUnsafePath
	}
	found := false
	err = walkSkillTree(dir, func(rel, _ string, _ fs.DirEntry, info os.FileInfo) error {
		if rel == ref.rel && info.Mode().IsRegular() {
			found = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return fspolicy.ErrUnsafePath
	}
	return nil
}

// lookupByName returns the project skill in the shelf whose display name
// case-insensitively matches name, or ok=false (ADR-072 Finding B fix).
// ResolveSkillName's doc comment promises matching "a skill slug (or its
// display name — matched case-insensitively against either) uniformly across
// shelves"; the registry/builtin branch already checks both s.ID and s.Name,
// but the project shelf was keyed and matched by slug alone, so a mount's
// SKILL.md with a `name:` distinct from its directory slug was unreachable by
// that name via any path (agent, /<skill>, delegate's requested_skill). This
// closes that gap, matching the registry/builtin branch's behaviour exactly.
//
// Iterates in deterministic (sorted slug) order so a display-name collision
// between two project skills always resolves to the same winner rather than
// depending on Go's randomised map iteration order.
func (shelf ProjectShelf) lookupByName(name string) (ProjectSkill, bool) {
	keys := make([]string, 0, len(shelf))
	for k := range shelf {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if strings.EqualFold(shelf[k].Name, name) {
			return shelf[k], true
		}
	}
	return ProjectSkill{}, false
}

// MergeProjectSkills combines every mount's discovered project skills into
// one per-workspace project shelf (D4.1 rank 1). A cross-mount slug collision
// — two mounts on the same workspace carrying the same slug — resolves by
// byte-wise ascending mount-name order (FR-029: Go's default sort.Strings,
// not locale-aware, not case-folded, not Unicode-normalised), the same
// deterministic rule D7 uses for instruction files; the first (alphabetically
// earliest) mount wins and the collision is recorded naming both mounts
// (D4.2's ordering rule).
func MergeProjectSkills(mounts []ProjectMount) (ProjectShelf, []SlugCollision) {
	shelf, collisions, _ := mergeProjectSkills(mounts, projectScan{})
	return shelf, collisions
}

// MergeProjectSkillsChecked is MergeProjectSkills for a caller that must not
// act on a partial scan (a workspace-specific skill change): err is non-nil
// when any mount could not be inspected completely, and then the shelf may be
// missing skills that do exist.
func MergeProjectSkillsChecked(mounts []ProjectMount) (ProjectShelf, []SlugCollision, error) {
	return mergeProjectSkills(mounts, projectScan{strict: true})
}

// LookupProjectSkillChecked inspects only the requested slug's candidates,
// case-insensitively, across every mount and recognised skills directory.
// Unreadable directories or target files still return an error: neither can
// prove the target absent. Unrelated skill contents are never read. An empty
// slug requests the management inventory, omitting unsafe links.
func LookupProjectSkillChecked(mounts []ProjectMount, slug string) (ProjectShelf, []SlugCollision, error) {
	return mergeProjectSkills(mounts, projectScan{requestedSlug: slug})
}

// ProjectSkillSlugs includes unsafe candidates whose keys must be retained.
// An unsafe shelf can hide any name, so it leaves the answer incomplete.
func ProjectSkillSlugs(mounts []ProjectMount) (map[string]struct{}, error) {
	slugs := make(map[string]struct{})
	shelf, _, err := mergeProjectSkills(mounts, projectScan{linked: slugs})
	if err != nil {
		return nil, err
	}
	for slug := range shelf {
		slugs[slug] = struct{}{}
	}
	return slugs, nil
}

func mergeProjectSkills(mounts []ProjectMount, scan projectScan) (ProjectShelf, []SlugCollision, error) {
	sorted := make([]ProjectMount, len(mounts))
	copy(sorted, mounts)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	shelf := make(ProjectShelf)
	winningMount := make(map[string]string) // slug (case-folded) -> owning mount name
	var collisions []SlugCollision
	var incomplete error

	for _, m := range sorted {
		discovered, dirCollisions, err := discoverProjectSkills(m, scan)
		incomplete = errors.Join(incomplete, err)
		collisions = append(collisions, dirCollisions...)

		for _, ps := range discovered {
			key := strings.ToLower(ps.ID)
			if existing, already := shelf[key]; already {
				collisions = append(collisions, SlugCollision{
					Slug:              ps.ID,
					WinnerDescription: "mount " + winningMount[key],
					Locations: []CollisionLocation{
						{Description: "mount " + winningMount[key], Path: existing.Path},
						{Description: "mount " + m.Name, Path: ps.Path},
					},
				})
				slog.Warn("skills: project skill slug collision across mounts; earlier mount name wins",
					"slug", ps.ID, "winner", winningMount[key], "loser", m.Name)
				continue
			}
			shelf[key] = ps
			winningMount[key] = m.Name
		}
	}

	return shelf, collisions, incomplete
}

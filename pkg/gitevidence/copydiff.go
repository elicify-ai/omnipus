package gitevidence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// copyDiffFileLimit is the largest file, on either side, whose content a
// copy diff reads to show a patch. A larger file is still reported, and
// still counts in the marker, but its patch is omitted.
const copyDiffFileLimit = 8 << 20

// copyDiffPortionLimit is the most old file content a copy diff holds in
// memory at once: old contents are read in portions of at most this many
// bytes, and each portion's patches are made before the next is read. One
// file stays within copyDiffFileLimit, so a portion always fits at least
// one file. A variable so a test can make portions small.
var copyDiffPortionLimit int64 = 16 << 20 //nolint:gochecknoglobals // test seam for the memory bound above

// copyDiffTooLargePatch stands in for the patch of a file above
// copyDiffFileLimit.
const copyDiffTooLargePatch = "(file too large to show — patch omitted)"

// SecretCheck reports whether data, the content of path, holds a sensitive
// value, with a short label that does not repeat the value.
type SecretCheck func(path string, data []byte) (found bool, detail string)

// CopyDiff is an isolated copy's files compared with the commit the copy was
// made from (#1979 FR-032).
type CopyDiff struct {
	// Evidence lists every changed path, new files included. A path whose
	// content holds a sensitive value has its patch withheld.
	Evidence *DiffEvidence
	// Marker is the sha256 of the full diff (every changed path with its old
	// and new content id), taken before any size limit or withheld patch.
	// The same files give the same marker; any change to them a new one.
	Marker string
}

// DiffCopySinceBase compares the files of the isolated copy at copyDir with
// the commit base of the project at repoDir. It reads the project's objects
// and the copy's files and writes nothing into either: git runs in an empty
// git folder of Omnipus with a private index, the same way the end-of-copy
// check does (filesDiffer). New files count unless the ignore rules skip
// them. secrets is mandatory: every content read is checked before any patch
// is made from it. All old contents are read with one git call.
func DiffCopySinceBase(ctx context.Context, repoDir, copyDir, base string, secrets SecretCheck) (CopyDiff, error) {
	if secrets == nil {
		return CopyDiff{}, errors.New("gitevidence: copy diff refused: no secret check configured (MIN-5 fail-closed)")
	}
	cd, done, err := openCopyDiffer(ctx, repoDir, copyDir, base)
	if err != nil {
		return CopyDiff{}, err
	}
	defer done()
	cd.secrets = secrets
	return cd.diff(base)
}

// CopyDiffMarker is the Marker of DiffCopySinceBase without the patches: it
// lists the changed paths and their content ids only, reads no file content
// beyond what git needs for the ids, and so needs no secret check. It is the
// cheap form for "has anything changed since the last look" (#1979 FR-032).
func CopyDiffMarker(ctx context.Context, repoDir, copyDir, base string) (string, error) {
	cd, done, err := openCopyDiffer(ctx, repoDir, copyDir, base)
	if err != nil {
		return "", err
	}
	defer done()
	entries, err := cd.entries(base)
	if err != nil {
		return "", err
	}
	return copyDiffMarker(entries), nil
}

// openCopyDiffer checks the inputs and prepares the empty git folder a copy
// diff runs in; done removes that folder.
func openCopyDiffer(ctx context.Context, repoDir, copyDir, base string) (*copyDiffer, func(), error) {
	if !isFullCommitID(base) {
		return nil, nil, fmt.Errorf("gitevidence: copy diff: %q is not a full commit id", base)
	}
	if err := VerifyCopyGitDir(copyDir, repoDir); err != nil {
		return nil, nil, err
	}
	src, err := InspectRepository(repoDir)
	if err != nil {
		return nil, nil, err
	}
	root, err := filepath.EvalSymlinks(copyDir)
	if err != nil {
		return nil, nil, fmt.Errorf("gitevidence: copy diff: resolve copy: %w", err)
	}
	g, err := newEngineGitDir(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err = g.writeExcludes(ctx, src); err != nil {
		g.close()
		return nil, nil, err
	}
	cd := &copyDiffer{ctx: ctx, g: g, copyDir: copyDir, root: root,
		call: engineCall{objects: src.objectsDir(), workTree: copyDir, index: filepath.Join(g.dir, "omnipus-diff-index")}}
	return cd, g.close, nil
}

type copyDiffer struct {
	ctx     context.Context
	g       *engineGitDir
	call    engineCall
	copyDir string
	root    string // copyDir with links resolved
	secrets SecretCheck
}

// copyDiffEntry is one changed path: its old blob (empty for a new file)
// and its new content id (empty for a deleted file).
type copyDiffEntry struct {
	path   string
	kind   string
	oldID  string
	newID  string
	link   bool
	reason string
}

func (cd *copyDiffer) run(stdin string, args ...string) (string, error) {
	c := cd.call
	c.stdin = stdin
	full := make([]string, 0, 6+len(args))
	full = append(full, "-c", "core.splitIndex=false", "-c", "core.untrackedCache=false", "-c", "core.excludesFile="+os.DevNull)
	return cd.g.run(cd.ctx, c, append(full, args...)...)
}

func (cd *copyDiffer) diff(base string) (CopyDiff, error) {
	entries, err := cd.entries(base)
	if err != nil {
		return CopyDiff{}, err
	}
	ev := &DiffEvidence{FromHash: base, ToHash: "(isolated copy, includes uncommitted changes)", Total: len(entries)}
	sizes, err := cd.oldSizes(entries)
	if err != nil {
		return CopyDiff{}, err
	}
	for _, portion := range copyDiffPortions(entries, sizes) {
		old, rerr := cd.oldContents(portion, sizes)
		if rerr != nil {
			return CopyDiff{}, rerr
		}
		for _, e := range portion {
			patch, perr := cd.patch(e, old[e.oldID])
			if perr != nil {
				return CopyDiff{}, perr
			}
			ev.Files = append(ev.Files, FileDiff{Path: e.path, Kind: e.kind, Patch: patch})
		}
	}
	ev.Matched = len(ev.Files)
	return CopyDiff{Evidence: ev, Marker: copyDiffMarker(entries)}, nil
}

// entries lists the changed paths with their content ids.
func (cd *copyDiffer) entries(base string) ([]copyDiffEntry, error) {
	entries, err := cd.changedPaths(base)
	if err != nil {
		return nil, err
	}
	return cd.contentIDs(base, entries)
}

// copyDiffMarker is the sha256 of every changed path with its kind and its
// old and new content ids.
func copyDiffMarker(entries []copyDiffEntry) string {
	marker := sha256.New()
	for _, e := range entries {
		fmt.Fprintf(marker, "%s\x00%s\x00%s\x00%s\x00", e.kind, e.path, e.oldID, e.newID)
	}
	return hex.EncodeToString(marker.Sum(nil))
}

// changedPaths lists the copy's tracked changes against base and its new
// files, sorted by path.
func (cd *copyDiffer) changedPaths(base string) ([]copyDiffEntry, error) {
	if _, err := cd.run("", "read-tree", base); err != nil {
		return nil, err
	}
	if _, err := cd.run("", "update-index", "-q", "--refresh", "--ignore-submodules"); err != nil {
		return nil, err
	}
	out, err := cd.run("", "diff-files", "-z", "--name-status", "--ignore-submodules=all")
	if err != nil {
		return nil, err
	}
	var entries []copyDiffEntry
	fields := splitNUL(out)
	if len(fields)%2 != 0 {
		return nil, fmt.Errorf("gitevidence: copy diff: unexpected diff-files output")
	}
	for i := 0; i < len(fields); i += 2 {
		kind := "modify"
		if strings.HasPrefix(fields[i], "D") {
			kind = "delete"
		}
		entries = append(entries, copyDiffEntry{path: fields[i+1], kind: kind})
	}
	others, err := cd.run("", "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	for _, p := range splitNUL(others) {
		entries = append(entries, copyDiffEntry{path: p, kind: "insert"})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	return entries, nil
}

// contentIDs fills the old blob of every changed tracked path from base, and
// the new content id of every path still in the copy: the blob id git would
// give the file, computed without writing it, or the link text of a link.
func (cd *copyDiffer) contentIDs(base string, entries []copyDiffEntry) ([]copyDiffEntry, error) {
	tracked := make(map[string]bool)
	for _, e := range entries {
		if e.kind != "insert" {
			tracked[e.path] = true
		}
	}
	if len(tracked) > 0 {
		// One listing of the whole base tree, filtered here: passing every
		// changed path as an argument breaks with very many files.
		out, err := cd.run("", "ls-tree", "-r", "-z", "--full-tree", base)
		if err != nil {
			return nil, err
		}
		ids := make(map[string]string, len(tracked))
		for _, rec := range splitNUL(out) {
			meta, path, ok := strings.Cut(rec, "\t")
			parts := strings.Fields(meta)
			if !ok || len(parts) != 3 {
				return nil, fmt.Errorf("gitevidence: copy diff: unexpected ls-tree output")
			}
			if tracked[path] {
				ids[path] = parts[2]
			}
		}
		for i := range entries {
			if entries[i].kind != "insert" {
				entries[i].oldID = ids[entries[i].path]
			}
		}
	}
	var plain []int
	for i := range entries {
		e := &entries[i]
		if e.kind == "delete" {
			continue
		}
		full, err := cd.inCopy(e.path)
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(full)
		switch {
		case errors.Is(err, os.ErrNotExist):
			e.kind, e.newID = "delete", ""
			if e.oldID == "" {
				e.kind = "" // came and went between the listing and now
			}
		case err != nil:
			return nil, fmt.Errorf("gitevidence: copy diff: read %s: %w", e.path, err)
		case info.Mode()&os.ModeSymlink != 0:
			target, lerr := os.Readlink(full)
			if lerr != nil {
				return nil, fmt.Errorf("gitevidence: copy diff: read link %s: %w", e.path, lerr)
			}
			e.link, e.newID = true, "link:"+target
		case !info.Mode().IsRegular():
			e.newID, e.reason = "special:"+info.Mode().Type().String(), "(not a plain file — content not shown)"
		case strings.ContainsAny(e.path, "\n\r"):
			// A line break in the name cannot pass hash-object's path list;
			// size and change time stand in for the content id.
			e.newID = fmt.Sprintf("unlisted:%d:%d", info.Size(), info.ModTime().UnixNano())
			e.reason = "(file name holds a line break — content not shown)"
		default:
			plain = append(plain, i)
		}
	}
	if len(plain) > 0 {
		paths := make([]string, len(plain))
		for k, i := range plain {
			paths[k] = entries[i].path
		}
		out, err := cd.run(strings.Join(paths, "\n")+"\n", "hash-object", "--no-filters", "--stdin-paths")
		if err != nil {
			return nil, err
		}
		ids := strings.Fields(out)
		if len(ids) != len(plain) {
			return nil, fmt.Errorf("gitevidence: copy diff: hash-object returned %d ids for %d files", len(ids), len(plain))
		}
		for k, i := range plain {
			entries[i].newID = ids[k]
		}
	}
	// A path that came and went, or whose content is back to base, is no
	// change.
	kept := make([]copyDiffEntry, 0, len(entries))
	for _, e := range entries {
		if e.kind != "" && (e.kind != "modify" || e.oldID != e.newID) {
			kept = append(kept, e)
		}
	}
	return kept, nil
}

// inCopy is path inside the copy. A path that leaves the copy, through
// ".." or a linked folder, is refused.
func (cd *copyDiffer) inCopy(path string) (string, error) {
	full := filepath.Join(cd.copyDir, filepath.FromSlash(path))
	parent, err := filepath.EvalSymlinks(filepath.Dir(full))
	if errors.Is(err, os.ErrNotExist) {
		return full, nil
	}
	if err != nil {
		return "", fmt.Errorf("gitevidence: copy diff: resolve %s: %w", path, err)
	}
	if !insideDir(cd.root, parent) {
		return "", fmt.Errorf("gitevidence: copy diff: %s leads outside the copy", path)
	}
	return full, nil
}

// oldBlob is an old file content: its size, and its bytes when it is
// within copyDiffFileLimit.
type oldBlob struct {
	size int64
	data string // a part of the portion's git output, not a copy
}

// oldSizes returns the size of every old blob the entries name, with one
// git call.
func (cd *copyDiffer) oldSizes(entries []copyDiffEntry) (map[string]int64, error) {
	sizes := make(map[string]int64)
	var ids []string
	for _, e := range entries {
		if e.oldID != "" {
			if _, seen := sizes[e.oldID]; !seen {
				sizes[e.oldID] = 0
				ids = append(ids, e.oldID)
			}
		}
	}
	if len(ids) == 0 {
		return sizes, nil
	}
	out, err := cd.run(strings.Join(ids, "\n")+"\n", "cat-file", "--batch-check=%(objectname) %(objecttype) %(objectsize)")
	if err != nil {
		return nil, err
	}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		parts := strings.Fields(line)
		if len(parts) != 3 {
			return nil, fmt.Errorf("gitevidence: copy diff: unexpected cat-file output %q", line)
		}
		n, perr := strconv.ParseInt(parts[2], 10, 64)
		if perr != nil {
			return nil, fmt.Errorf("gitevidence: copy diff: unexpected cat-file size %q", line)
		}
		sizes[parts[0]] = n
	}
	return sizes, nil
}

// copyDiffPortions splits the entries, in order, into portions whose old
// contents to read add up to at most copyDiffPortionLimit. An entry with no
// old content to read (new, too large, or not shown) costs nothing.
func copyDiffPortions(entries []copyDiffEntry, sizes map[string]int64) [][]copyDiffEntry {
	var portions [][]copyDiffEntry
	start := 0
	var used int64
	inCur := make(map[string]bool)
	for i, e := range entries {
		cost := int64(0)
		if size := sizes[e.oldID]; e.oldID != "" && e.reason == "" && size <= copyDiffFileLimit && !inCur[e.oldID] {
			cost = size
		}
		if cost > 0 && used+cost > copyDiffPortionLimit && i > start {
			portions = append(portions, entries[start:i])
			start, used, inCur = i, 0, make(map[string]bool)
		}
		if cost > 0 {
			inCur[e.oldID] = true
			used += cost
		}
	}
	if start < len(entries) {
		portions = append(portions, entries[start:])
	}
	return portions
}

// oldContents reads the old contents one portion needs with one git call:
// every old blob it names within copyDiffFileLimit.
func (cd *copyDiffer) oldContents(portion []copyDiffEntry, sizes map[string]int64) (map[string]oldBlob, error) {
	blobs := make(map[string]oldBlob)
	var small []string
	for _, e := range portion {
		if e.oldID == "" {
			continue
		}
		if _, seen := blobs[e.oldID]; seen {
			continue
		}
		size := sizes[e.oldID]
		blobs[e.oldID] = oldBlob{size: size}
		if e.reason == "" && size <= copyDiffFileLimit {
			small = append(small, e.oldID)
		}
	}
	if len(small) == 0 {
		return blobs, nil
	}
	out, err := cd.run(strings.Join(small, "\n")+"\n", "cat-file", "--batch")
	if err != nil {
		return nil, err
	}
	rest := out
	for range small {
		header, body, ok := strings.Cut(rest, "\n")
		parts := strings.Fields(header)
		if !ok || len(parts) != 3 {
			return nil, fmt.Errorf("gitevidence: copy diff: unexpected cat-file output %q", header)
		}
		n, perr := strconv.Atoi(parts[2])
		if perr != nil || n < 0 || len(body) < n+1 || body[n] != '\n' {
			return nil, fmt.Errorf("gitevidence: copy diff: unexpected cat-file output for %s", parts[0])
		}
		blobs[parts[0]] = oldBlob{size: int64(n), data: body[:n]}
		rest = body[n+1:]
	}
	return blobs, nil
}

// patch renders one entry: the content of both sides is checked for
// sensitive values before any patch is made from it.
func (cd *copyDiffer) patch(e copyDiffEntry, old oldBlob) (string, error) {
	if e.reason != "" {
		return e.reason, nil
	}
	if old.size > copyDiffFileLimit {
		return copyDiffTooLargePatch, nil
	}
	oldC := []byte(old.data)
	var newC []byte
	switch {
	case e.kind == "delete":
	case e.link:
		newC = []byte(strings.TrimPrefix(e.newID, "link:"))
	default:
		full, err := cd.inCopy(e.path)
		if err != nil {
			return "", err
		}
		data, err := readPlainFile(full, copyDiffFileLimit)
		if err != nil {
			if errors.Is(err, errNotPlainFile) {
				return "(not a plain file — content not shown)", nil
			}
			if tooLarge(full) {
				return copyDiffTooLargePatch, nil
			}
			return "", fmt.Errorf("gitevidence: copy diff: read %s: %w", e.path, err)
		}
		newC = data
	}
	for _, side := range [][]byte{oldC, newC} {
		if found, detail := cd.secrets(e.path, side); found {
			logger.WarnCF("gitevidence",
				"withholding copy diff patch from evidence: sensitive value detected (MIN-5)",
				map[string]any{"path": e.path, "kind": e.kind, "detail": detail})
			return secretWithheldPatch, nil
		}
	}
	return renderWorkingTreePatch(string(oldC), string(newC)), nil
}

func tooLarge(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.Size() > copyDiffFileLimit
}

func splitNUL(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\x00"), "\x00")
}

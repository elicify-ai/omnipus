package skills

// #1963 backend tests round 2 (test author lane, GLM; brief be-tests-r2). This
// file pins the STAGING-CLASSIFICATION half of the ten extra refusal cases the
// independent code check left OPEN (checker-be-code-report-v1.md section 6,
// rows 1-10); the HTTP/audit half (400, exactly one refused skill.write entry,
// safe body, no residue) is pinned by the same-named tests in
// pkg/gateway/rest_skills_upload_refusals_r2_test.go. The oracle for every
// input-originated case: staging errors.Is(err, ErrUploadRefused) with the rule
// and the offending entry in the reason, never content or a server path, and
// nothing left staged.
//
// Rows covered here (checker report section 6): 1 corrupt compressed entry,
// 2 file/folder clash in both orders, 3 overlong entry name and the 200-byte
// entryLabel cut, 4 NUL in an entry name, 5 root SKILL.md as a directory,
// 6 aggregate expansion with exact budget boundaries, 7 truncated/empty
// archives, 8 storage faults that must NOT be refusals, and the >50 MiB upload
// member of row 9. Row 10 is audit-count only and lives at the gateway layer.
//
// F1 (checker report section 4): with strict ZIP-path checking
// (GODEBUG=zipinsecurepath=0) a traversal archive must give the SAME typed
// refusal as under the default. Today zip.OpenReader returns
// "zip: insecure file path", which isCorruptZip does not classify, so the
// caller sees a raw error (502, no audit). RED on this head by design.
//
// F3 (checker report section 4): an accepted JSON-shaped frontmatter declaring
// the version must give the SAME label in the upload result (UploadInstallResult)
// and the skill list. The list's parser reads JSON frontmatter through
// encoding/json (case-insensitive key match), the upload result reads only the
// YAML map's exact lowercase key, so `"Version":"2.3.4"` loses its label. RED
// on this head by design; the lowercase variant documents parity.
//
// Failability of the passing rows: each documents behavior that today holds;
// the mutant named in be-tests-r2-report-v1.md per test is the one-line
// production change that would turn it red. No production file is changed by
// this diff.
//
// Fix round (be-tests-fix, checker-be-diff-report-v1.md section 3): C2 — the
// row-5 rule oracle requires the rule meaning (folder/directory plus
// must-be-a-file), not just the entry name; boundary — the budget
// expectations use the spec's fixed 50 MiB constant, not the production
// MaxUploadedSkillPackageBytes, so a changed production limit fails them.

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Content markers planted inside entry bodies. A refusal reason must never
// carry them (issue #1573: rule plus entry name, never content).
const (
	r2CorruptMarker  = "1573r2-corrupt-content-secret"
	r2ClashMarker    = "1573r2-clash-content-secret"
	r2NulMarker      = "1573r2-nul-content-secret"
	r2RootDirMarker  = "1573r2-rootdir-content-secret"
	r2TruncatedLabel = "1573r2-truncated-entry"
)

// r2SetStrictZipPaths turns on strict ZIP-path checking for this test only.
// archive/zip reads the zipinsecurepath GODEBUG setting dynamically
// (godebug.New("zipinsecurepath") in the pinned toolchain's reader.go, whose
// own tests drive it with t.Setenv), so the in-process change takes effect.
func r2SetStrictZipPaths(t *testing.T) {
	t.Helper()
	strict := "zipinsecurepath=0"
	if cur := os.Getenv("GODEBUG"); cur != "" {
		strict = cur + ",zipinsecurepath=0"
	}
	t.Setenv("GODEBUG", strict)
}

// r2cyclic repeats a small buffer forever, so a bounded copy can stream a
// multi-megabyte entry body without holding it in memory.
type r2cyclic struct {
	buf []byte
	off int
}

func newR2Cyclic(fill byte) *r2cyclic {
	return &r2cyclic{buf: bytes.Repeat([]byte{fill}, 4096)}
}

func (c *r2cyclic) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	n := copy(p, c.buf[c.off:])
	c.off = (c.off + n) % len(c.buf)
	return n, nil
}

// r2BigEntry is one streamed archive entry: size bytes of fill, or exactly
// body when it carries real content (the root instruction).
type r2BigEntry struct {
	name string
	size int64
	fill byte
	mode fs.FileMode
	body []byte
}

// r2WriteBigZip writes the ordered entries to path, streaming each body so the
// test never holds more than a few KiB of entry content.
func r2WriteBigZip(t *testing.T, path string, entries []r2BigEntry) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	zw := zip.NewWriter(f)
	for _, e := range entries {
		mode := e.mode
		if mode == 0 {
			mode = 0o644
		}
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(mode)
		w, createErr := zw.CreateHeader(h)
		require.NoError(t, createErr)
		if e.body != nil {
			_, writeErr := w.Write(e.body)
			require.NoError(t, writeErr)
			continue
		}
		_, copyErr := io.CopyN(w, newR2Cyclic(e.fill), e.size)
		require.NoError(t, copyErr)
	}
	require.NoError(t, zw.Close())
}

// r2ValidInstruction is a valid root SKILL.md body for slug, sized into the
// aggregate budget rows (its bytes count toward the expanded total).
func r2ValidInstruction(slug string) string { return validFor(slug) }

// --- row 1: corrupt compressed entry ---------------------------------------

// TestStageUploadedSkill1573R2_CorruptEntryIsTypedRefusal (checker row 1): a
// valid root instruction followed by a compressed asset whose data was flipped
// mid-stream must be a TYPED refusal naming the entry, with nothing staged.
// Existing non-ZIP-marker tests never exercise decompression after earlier
// files were written; this does.
// Mutant: removing zip.ErrChecksum from utils' isCorruptZip (or dropping the
// flate CorruptInputError arm) turns this raw.
func TestStageUploadedSkill1573R2_CorruptEntryIsTypedRefusal(t *testing.T) {
	upload := filepath.Join(t.TempDir(), "1573r2-corrupt.zip")
	refusal1573WriteZip(t, upload, []refusal1573ZipEntry{
		{name: "SKILL.md", mode: 0o644, body: validFor("1573r2-corrupt")},
		{name: "1573r2-asset.bin", mode: 0o644, body: strings.Repeat(r2CorruptMarker+"abcdefghij", 200)},
	})
	raw, err := os.ReadFile(upload)
	require.NoError(t, err)
	corrupt := r2CorruptLastEntryData(t, raw)
	require.NoError(t, os.WriteFile(upload, corrupt, 0o600))

	stagingRoot := t.TempDir()
	_, _, err = StageUploadedSkill(upload, stagingRoot)
	r2AssertTypedRefusal(t, err, stagingRoot, "1573r2-asset.bin",
		[]string{"read", "extract", "corrupt", "invalid", "checksum", "zip"},
		[]string{r2CorruptMarker})
}

// r2CorruptLastEntryData flips one byte inside the LAST entry's compressed
// data (the byte at cd-80 is compressed payload: the last entry streams a
// multi-hundred-byte body, and only its trailing data descriptor sits closer
// to the central directory). The deterministic flip yields a corrupt flate
// stream or a CRC mismatch — both are the archive's own bytes.
func r2CorruptLastEntryData(t *testing.T, zipBytes []byte) []byte {
	t.Helper()
	cd := bytes.LastIndex(zipBytes, []byte("PK\x01\x02"))
	require.GreaterOrEqual(t, cd, 200, "fixture too small for a mid-data flip")
	offset := cd - 80
	out := bytes.Clone(zipBytes)
	out[offset] ^= 0xFF
	return out
}

// --- row 2: file/folder clash in both orders --------------------------------

// TestStageUploadedSkill1573R2_FileDirectoryCollisionIsTypedRefusal (checker
// row 2): an entry name that is first a file then needs a folder under it, and
// the reverse order, are the archive's fault — typed refusals naming the
// offending entry, not raw server PathErrors.
// Mutant: dropping syscall.ENOTDIR/EISDIR from utils' entryPathError turns
// both subtests raw.
func TestStageUploadedSkill1573R2_FileDirectoryCollisionIsTypedRefusal(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entries []refusal1573ZipEntry
	}{
		{
			name: "file_then_child",
			entries: []refusal1573ZipEntry{
				{name: "SKILL.md", mode: 0o644, body: validFor("1573r2-clash-a")},
				{name: "1573r2-clash-a", mode: 0o644, body: r2ClashMarker},
				{name: "1573r2-clash-a/child.txt", mode: 0o644, body: r2ClashMarker},
			},
		},
		{
			name: "child_then_file",
			entries: []refusal1573ZipEntry{
				{name: "SKILL.md", mode: 0o644, body: validFor("1573r2-clash-b")},
				{name: "1573r2-clash-b/child.txt", mode: 0o644, body: r2ClashMarker},
				{name: "1573r2-clash-b", mode: 0o644, body: r2ClashMarker},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upload := filepath.Join(t.TempDir(), "1573r2-clash.zip")
			refusal1573WriteZip(t, upload, tc.entries)
			stagingRoot := t.TempDir()
			_, _, err := StageUploadedSkill(upload, stagingRoot)
			r2AssertTypedRefusal(t, err, stagingRoot, "1573r2-clash",
				[]string{"path", "cannot", "created", "entry"},
				[]string{r2ClashMarker})
		})
	}
}

// --- row 3: overlong entry name and the 200-byte entryLabel cut --------------

// TestStageUploadedSkill1573R2_LongEntryLabelIsBounded (checker row 3): the
// label an error text carries for an entry name is the normalized first 200
// bytes plus "..." — valid UTF-8, quoted, never the full overlong suffix —
// and it must not depend on the filesystem (symlink entries are rejected
// before any disk write, so 199/200/201 and the multibyte cut are
// deterministic). The impossible-disk-component row drives the same bound
// through ENAMETOOLONG.
// Mutant: changing utils' maxEntryLabelBytes (or dropping its
// strings.ToValidUTF8) moves or breaks the cut this test pins.
func TestStageUploadedSkill1573R2_LongEntryLabelIsBounded(t *testing.T) {
	const cut = 200
	for _, tc := range []struct {
		name      string
		entryName string // the archive entry's name
		label     string // the exact bounded label the reason must carry
		full      bool   // whether the whole name fits the 200-byte bound
	}{
		{name: "ascii_199_full_label", entryName: strings.Repeat("a", 199), label: strings.Repeat("a", 199), full: true},
		{name: "ascii_200_full_label", entryName: strings.Repeat("a", 200), label: strings.Repeat("a", 200), full: true},
		{name: "ascii_201_cut_at_200", entryName: strings.Repeat("a", 201), label: strings.Repeat("a", cut) + "...", full: false},
		// 199 ASCII bytes then a 4-byte emoji: byte 200 lands inside the
		// rune, so the cut drops the partial byte and keeps valid UTF-8.
		{name: "multibyte_cut_at_200", entryName: strings.Repeat("a", 199) + "\U0001F3AFtail", label: strings.Repeat("a", 199) + "...", full: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upload := filepath.Join(t.TempDir(), "1573r2-label.zip")
			refusal1573WriteZip(t, upload, []refusal1573ZipEntry{
				{name: "SKILL.md", mode: 0o644, body: validFor("1573r2-label")},
				{name: tc.entryName, mode: fs.ModeSymlink | 0o777, body: "/etc/1573r2-label-target"},
			})
			stagingRoot := t.TempDir()
			_, _, err := StageUploadedSkill(upload, stagingRoot)
			require.Error(t, err, "a symlink entry is always refused")
			require.ErrorIs(t, err, ErrUploadRefused,
				"the symlink refusal must stay typed; got %q", err)

			reason := err.Error()
			assert.Contains(t, reason, `"`+tc.label+`"`,
				"the reason must carry the bounded entry label inside quotes; got %q", reason)
			assert.True(t, utf8.ValidString(reason),
				"the reason must stay valid UTF-8 after the label cut")
			if !tc.full {
				assert.NotContains(t, reason, tc.entryName,
					"the reason must not leak the full overlong name")
				assert.NotContains(t, reason, "tail",
					"the reason must not leak the name's suffix")
			}
			assert.True(t, refusal1573MentionsAny(reason, []string{"symlink", "symbolic", "link"}),
				"the reason must name the symlink rule; got %q", reason)
			left, readErr := os.ReadDir(stagingRoot)
			require.NoError(t, readErr)
			assert.Empty(t, left, "a refused upload leaves nothing staged")
		})
	}

	// An impossible disk component (a single 400-byte name, over Linux's
	// 255-byte component limit) must refuse through the same bounded label,
	// and the impossible name must be the only defect.
	t.Run("impossible_component_enametoolong", func(t *testing.T) {
		longName := strings.Repeat("d", 400)
		upload := filepath.Join(t.TempDir(), "1573r2-longname.zip")
		refusal1573WriteZip(t, upload, []refusal1573ZipEntry{
			{name: "SKILL.md", mode: 0o644, body: validFor("1573r2-longname")},
			{name: longName, mode: 0o644, body: "x"},
		})
		stagingRoot := t.TempDir()
		_, _, err := StageUploadedSkill(upload, stagingRoot)
		r2AssertTypedRefusal(t, err, stagingRoot,
			strings.Repeat("d", cut)+"...",
			[]string{"path", "cannot", "created"}, nil)
	})
}

// --- row 4: NUL in an entry name ---------------------------------------------

// TestStageUploadedSkill1573R2_NulEntryNameIsTypedRefusal (checker row 4): a
// NUL byte inside an entry name cannot be created on any disk — the refusal
// must be typed, carry the safely ESCAPED name, never a raw control character
// and never a server path.
// Mutant: formatting the label with %s instead of %q in utils' entryPathError
// puts the raw NUL into the reason and fails this test.
func TestStageUploadedSkill1573R2_NulEntryNameIsTypedRefusal(t *testing.T) {
	upload := filepath.Join(t.TempDir(), "1573r2-nul.zip")
	refusal1573WriteZip(t, upload, []refusal1573ZipEntry{
		{name: "SKILL.md", mode: 0o644, body: validFor("1573r2-nul")},
		{name: "1573r2-bad\x00name.txt", mode: 0o644, body: r2NulMarker},
	})
	stagingRoot := t.TempDir()
	_, _, err := StageUploadedSkill(upload, stagingRoot)
	// The reason carries the SAFELY ESCAPED name (%q renders the NUL as the
	// four characters \x00), never the raw control byte.
	r2AssertTypedRefusal(t, err, stagingRoot, `1573r2-bad\x00name.txt`,
		[]string{"path", "cannot", "created"}, []string{r2NulMarker})
	// The raw control byte must never reach text that leaves the server.
	assert.NotContains(t, err.Error(), "\x00",
		"the refusal reason must escape the NUL, not carry it raw")
	assert.NotContains(t, err.Error(), "1573r2-badname.txt",
		"the reason must keep the NUL visible as an escape, not drop it")
}

// --- row 5: root SKILL.md is a directory -------------------------------------

// TestStageUploadedSkill1573R2_RootInstructionDirectoryIsTypedRefusal (checker
// row 5): an explicit SKILL.md/ directory entry (with a child under it) is the
// uploader's mistake — the refusal must say the root instruction must be a
// file, and stay typed. The entry AND the rule meaning are checked separately
// (checker C2).
// Mutants: deleting the IsDir branch in validateStagedZipInstruction turns
// the read failure into a raw storage error and fails this test; collapsing
// the message to the entry name alone (refuseUpload("SKILL.md")) fails
// r2AssertRootInstructionFileRule below.
func TestStageUploadedSkill1573R2_RootInstructionDirectoryIsTypedRefusal(t *testing.T) {
	upload := filepath.Join(t.TempDir(), "1573r2-rootdir.zip")
	refusal1573WriteZip(t, upload, []refusal1573ZipEntry{
		{name: "SKILL.md/", mode: fs.ModeDir | 0o755},
		{name: "SKILL.md/inner.txt", mode: 0o644, body: r2RootDirMarker},
	})
	stagingRoot := t.TempDir()
	_, _, err := StageUploadedSkill(upload, stagingRoot)
	r2AssertTypedRefusal(t, err, stagingRoot, "SKILL.md",
		[]string{"folder", "file"}, []string{r2RootDirMarker})
	// C2: the entry name alone must not stand in for the broken rule.
	r2AssertRootInstructionFileRule(t, "the staging refusal", err.Error())
}

// r2AssertRootInstructionFileRule is the row-5 rule oracle (checker finding
// C2): the reason must carry the offending entry AND the rule meaning as two
// separate facts — that the root instruction sits in a FOLDER (or directory)
// and MUST be a FILE — never the entry name standing in for the broken rule.
func r2AssertRootInstructionFileRule(t *testing.T, where, reason string) {
	t.Helper()
	assert.Contains(t, reason, "SKILL.md", where+" must name the offending entry; got %q", reason)
	assert.True(t, refusal1573MentionsAny(reason, []string{"folder", "directory"}),
		where+" must say the root instruction sits in a folder/directory; got %q", reason)
	assert.Contains(t, reason, "file", where+" must say the root instruction must be a file; got %q", reason)
	assert.Contains(t, reason, "must", where+" must state the requirement, not just the entry; got %q", reason)
}

// --- row 6: aggregate expansion with exact budget boundaries ------------------

// r2SpecPackageBudgetBytes is the SPEC's 50 MiB upload-package budget
// (checker rows 6 and 9), pinned as an independent constant ON PURPOSE: an
// expectation derived from MaxUploadedSkillPackageBytes would scale with any
// production change instead of catching it (the checker's additional static
// limitation). A production limit moved to 51 MiB fails these tests.
const r2SpecPackageBudgetBytes = 50 * 1024 * 1024

// TestStageUploadedSkill1573R2_AggregateExpansionIsTypedRefusal (checker row
// 6): every asset strictly below the per-entry ceiling, but the expanded total
// over the 50 MiB package budget, is a typed refusal; the exact budget
// boundaries (instruction bytes counted) split refusal from success at ±1
// byte. Bodies are streamed so the test never holds the 50 MiB.
// Mutant: moving MaxUploadedSkillPackageBytes off the spec's 50 MiB changes
// which archives are accepted and fails the plus-one/over-budget rows, whose
// boundary comes from the fixed constant above.
func TestStageUploadedSkill1573R2_AggregateExpansionIsTypedRefusal(t *testing.T) {
	const budget = r2SpecPackageBudgetBytes
	md := r2ValidInstruction("1573r2-agg")
	mdLen := int64(len(md))
	fixedAssets := int64(12) * 4 * 1024 * 1024 // 48 MiB, each below the per-entry rule

	for _, tc := range []struct {
		name       string
		filler     int64
		wantStage  bool
		overBudget bool
	}{
		{name: "budget_minus_one_stages", filler: budget - fixedAssets - mdLen - 1, wantStage: true},
		{name: "budget_equal_stages", filler: budget - fixedAssets - mdLen, wantStage: true},
		{name: "budget_plus_one_refused", filler: budget - fixedAssets - mdLen + 1},
		{name: "over_budget_13x4mib_refused", filler: 4 * 1024 * 1024, overBudget: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Instruction + 12 fixed 4 MiB assets (every asset stays under
			// the per-entry ceiling); the filler carries the exact budget
			// delta, or the row-6 main case swaps it for a 13th 4 MiB asset.
			// The instruction carries REAL markdown: on the success rows it
			// must pass the staged-instruction check.
			entries := []r2BigEntry{{name: "SKILL.md", body: []byte(md)}}
			for i := 1; i <= 12; i++ {
				entries = append(entries, r2BigEntry{name: fmt.Sprintf("1573r2-agg-%02d.bin", i), size: 4 * 1024 * 1024, fill: 'x'})
			}
			if tc.overBudget {
				entries = append(entries, r2BigEntry{name: "1573r2-agg-13.bin", size: 4 * 1024 * 1024, fill: 'x'})
			} else {
				entries = append(entries, r2BigEntry{name: "1573r2-agg-fill.bin", size: tc.filler, fill: 'f'})
			}
			upload := filepath.Join(t.TempDir(), "1573r2-agg.zip")
			r2WriteBigZip(t, upload, entries)

			stagingRoot := t.TempDir()
			slug, stagedDir, err := StageUploadedSkill(upload, stagingRoot)
			if tc.wantStage {
				require.NoError(t, err, "the exact-budget archive must stage")
				assert.Equal(t, "1573r2-agg", slug)
				staged, readErr := os.ReadFile(filepath.Join(stagedDir, "SKILL.md"))
				require.NoError(t, readErr)
				assert.Equal(t, md, string(staged))
				return
			}
			r2AssertTypedRefusal(t, err, stagingRoot, "",
				[]string{"expanded", "size", "exceed", "bytes", "limit"}, nil)
		})
	}
}

// --- row 7: truncated archive, truncated entry data, empty uploads -----------

// TestStageUploadedSkill1573R2_TruncatedAndEmptyZipIsTypedRefusal (checker row
// 7): a truncated central directory, an entry whose compressed data is cut
// short, a zero-byte upload and a valid but empty archive are all the file's
// fault — typed refusals with the applicable safe rule, nothing staged.
// Mutant: removing io.ErrUnexpectedEOF (or zip.ErrFormat) from utils'
// isCorruptZip turns the truncation rows raw; deleting the os.ErrNotExist
// branch in validateStagedZipInstruction turns the empty-archive row raw.
func TestStageUploadedSkill1573R2_TruncatedAndEmptyZipIsTypedRefusal(t *testing.T) {
	for _, tc := range []struct {
		name      string
		build     func(t *testing.T, path string)
		entryName string
		ruleWords []string
	}{
		{
			name: "truncated_directory",
			build: func(t *testing.T, path string) {
				refusal1573WriteZip(t, path, []refusal1573ZipEntry{
					{name: "SKILL.md", mode: 0o644, body: validFor("1573r2-trunc-dir")},
				})
				raw, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Greater(t, len(raw), 60)
				require.NoError(t, os.WriteFile(path, raw[:len(raw)-30], 0o600))
			},
			entryName: "",
			ruleWords: []string{"zip", "invalid", "archive", "read"},
		},
		{
			name: "truncated_entry_data",
			build: func(t *testing.T, path string) {
				refusal1573WriteZip(t, path, []refusal1573ZipEntry{
					{name: "SKILL.md", mode: 0o644, body: validFor("1573r2-trunc-data")},
					{name: r2TruncatedLabel, mode: 0o644, body: strings.Repeat(r2CorruptMarker+"abcdefghij", 200)},
				})
				raw, err := os.ReadFile(path)
				require.NoError(t, err)
				cut := r2TruncateLastEntryData(t, raw)
				require.NoError(t, os.WriteFile(path, cut, 0o600))
			},
			entryName: r2TruncatedLabel,
			ruleWords: []string{"read", "extract", "unexpected", "eof", "corrupt", "invalid", "zip"},
		},
		{
			name: "zero_byte_upload",
			build: func(t *testing.T, path string) {
				require.NoError(t, os.WriteFile(path, nil, 0o600))
			},
			entryName: "",
			ruleWords: []string{"zip", "invalid", "archive", "read"},
		},
		{
			name: "valid_empty_archive",
			build: func(t *testing.T, path string) {
				refusal1573WriteZip(t, path, nil)
			},
			entryName: "",
			ruleWords: []string{"SKILL.md", "root"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upload := filepath.Join(t.TempDir(), "1573r2-trunc.zip")
			tc.build(t, upload)
			stagingRoot := t.TempDir()
			_, _, err := StageUploadedSkill(upload, stagingRoot)
			r2AssertTypedRefusal(t, err, stagingRoot, tc.entryName, tc.ruleWords, []string{r2CorruptMarker})
		})
	}
}

// r2TruncateLastEntryData removes 40 bytes from the tail of the LAST entry's
// compressed data and re-points the EOCD's directory offset (4 bytes at
// eocd+16) at the shifted central directory: the archive then opens cleanly
// and the failure surfaces mid-entry at extraction, where the last entry
// declares more data than the file physically holds.
func r2TruncateLastEntryData(t *testing.T, zipBytes []byte) []byte {
	t.Helper()
	eocd := bytes.LastIndex(zipBytes, []byte("PK\x05\x06"))
	require.GreaterOrEqual(t, eocd, 0)
	require.Equal(t, eocd+22, len(zipBytes),
		"fixture must end with a comment-free EOCD (no comment to shift)")
	// The central directory's true start comes from the EOCD's own size
	// field, not a signature scan: the compressed entry bytes may contain a
	// coincidental PK\x01\x02 sequence. The 40 bytes before the FIRST CD
	// record are the last entry's trailing data (plus its data descriptor,
	// which the reader never consults — sizes come from the directory), so
	// removing them truncates the entry's compressed data mid-stream.
	dirSize := int(binary.LittleEndian.Uint32(zipBytes[eocd+12 : eocd+16]))
	require.Greater(t, dirSize, 40)
	cdStart := eocd - dirSize
	require.Equal(t, []byte("PK\x01\x02"), zipBytes[cdStart:cdStart+4],
		"EOCD-derived directory start must point at the first CD record")
	out := make([]byte, 0, len(zipBytes)-40)
	out = append(out, zipBytes[:cdStart-40]...)
	out = append(out, zipBytes[cdStart:]...)
	newEOCD := eocd - 40
	newOffset := uint32(cdStart - 40)
	out[newEOCD+16] = byte(newOffset)
	out[newEOCD+17] = byte(newOffset >> 8)
	out[newEOCD+18] = byte(newOffset >> 16)
	out[newEOCD+19] = byte(newOffset >> 24)
	return out
}

// --- row 8: storage faults are NOT refusals ----------------------------------

// TestStageUploadedSkill1573R2_StorageFaultsAreNotRefusals (checker row 8):
// faults on this machine's side of staging must NOT come back as typed
// refusals (the gateway keeps 502 and writes no refused audit entry — pinned
// at the gateway layer). Every fixture is deterministic under root: an
// existing regular file where the staging root must go, a vanished upload,
// and a staging root path no disk can hold. A control row proves the same
// valid archive stages on a healthy root, so the rows fail for the fault, not
// the fixture.
// Mutant: mapping MkdirAll/Stat failures through refuseUpload in
// StageUploadedSkill turns every row into a refusal and fails this test.
func TestStageUploadedSkill1573R2_StorageFaultsAreNotRefusals(t *testing.T) {
	buildValidZip := func(t *testing.T, path string) {
		refusal1573WriteZip(t, path, []refusal1573ZipEntry{
			{name: "SKILL.md", mode: 0o644, body: validFor("1573r2-storage")},
		})
	}
	healthyRoot := t.TempDir()
	healthy := filepath.Join(t.TempDir(), "1573r2-storage.zip")
	buildValidZip(t, healthy)
	_, _, err := StageUploadedSkill(healthy, healthyRoot)
	require.NoError(t, err, "control: the same archive must stage on a healthy root")

	for _, tc := range []struct {
		name    string
		staging func(t *testing.T) string
		upload  func(t *testing.T) string
	}{
		{
			name: "staging_parent_is_a_regular_file",
			staging: func(t *testing.T) string {
				blocked := filepath.Join(t.TempDir(), "staging")
				require.NoError(t, os.WriteFile(blocked, []byte("occupied"), 0o600))
				return blocked
			},
			upload: func(t *testing.T) string { return healthy },
		},
		{
			name:    "upload_removed_before_stage",
			staging: func(t *testing.T) string { return t.TempDir() },
			upload: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "1573r2-vanished.zip")
			},
		},
		{
			name: "staging_root_path_too_long",
			staging: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), strings.Repeat("/staging-dir", 500))
			},
			upload: func(t *testing.T) string { return healthy },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stagingRoot := tc.staging(t)
			_, _, err := StageUploadedSkill(tc.upload(t), stagingRoot)
			require.Error(t, err, "the storage fault must not stage silently")
			assert.NotErrorIs(t, err, ErrUploadRefused,
				"a storage fault is the server's own failure and must NOT be a typed refusal; got %q", err)
		})
	}
}

// --- row 9: >50 MiB upload (audit promise pinned at the gateway) --------------

// TestStageUploadedSkill1573R2_UploadOverPackageLimitIsTypedRefusal (checker
// row 9): an upload bigger than the spec's 50 MiB package budget is refused
// before any read, typed, with THAT budget in the reason.
// Mutants: removing the size check in StageUploadedSkill (or refusing with a
// raw error instead) fails the typed-refusal assertions; moving the
// production limit to 51 MiB makes this 50 MiB + 1 upload slip past the size
// check and the reason no longer states the spec budget.
func TestStageUploadedSkill1573R2_UploadOverPackageLimitIsTypedRefusal(t *testing.T) {
	upload := filepath.Join(t.TempDir(), "1573r2-toobig.md")
	big := bytes.Repeat([]byte{0x61}, r2SpecPackageBudgetBytes+1)
	require.NoError(t, os.WriteFile(upload, big, 0o600))

	stagingRoot := t.TempDir()
	_, _, err := StageUploadedSkill(upload, stagingRoot)
	require.Error(t, err, "an over-budget upload must be refused")
	require.ErrorIs(t, err, ErrUploadRefused,
		"the size refusal must be typed; got %q", err)
	assert.Contains(t, err.Error(), fmt.Sprint(r2SpecPackageBudgetBytes),
		"the refusal must state the spec budget it enforces")
	left, readErr := os.ReadDir(stagingRoot)
	require.NoError(t, readErr)
	assert.Empty(t, left, "a refused upload leaves nothing staged")
}

// --- F1: strict ZIP-path checking must refuse like the default ---------------

// TestStageUploadedSkill1573R2_StrictZipPathIsTypedRefusal (checker finding
// F1): under GODEBUG=zipinsecurepath=0 the traversal archive must get the
// SAME typed refusal as under the default — ErrUploadRefused with the
// offending entry kept. RED on this head: zip.OpenReader returns
// "failed to open ZIP: zip: insecure file path", unclassified, and the entry
// name is lost. The fix direction (checker report): classify the
// archive-originated insecure-path result as a refusal and keep the entry.
func TestStageUploadedSkill1573R2_StrictZipPathIsTypedRefusal(t *testing.T) {
	r2SetStrictZipPaths(t)
	upload := filepath.Join(t.TempDir(), "1573r2-strict.zip")
	refusal1573WriteZip(t, upload, []refusal1573ZipEntry{
		{name: "SKILL.md", mode: 0o644, body: validFor("1573r2-strict")},
		{name: "../1573r2-escape.txt", mode: 0o644, body: refusal1573TraversalPayload},
	})
	stagingRoot := t.TempDir()
	_, _, err := StageUploadedSkill(upload, stagingRoot)
	r2AssertTypedRefusal(t, err, stagingRoot, "../1573r2-escape.txt",
		[]string{"path", "unsafe", "escape", "traversal", "outside", "insecure"},
		[]string{refusal1573TraversalPayload})
}

// --- F3: JSON-shaped frontmatter version parity ------------------------------

// TestUploadInstallResultR2_JSONFrontMatterVersionParity (checker finding F3):
// an accepted JSON-shaped frontmatter must give the SAME version label in the
// upload result (UploadInstallResult) and the skill list — the list's parser
// and the upload result must not disagree. RED on this head for the
// capitalized "Version" key: the loader's JSON fast path reads it
// (case-insensitive) as 2.3.4 while the upload result's exact lowercase YAML
// key lookup loses it. The lowercase variant already holds and pins it.
// Mutant: making the list's JSON fast path case-sensitive (or teaching
// UploadInstallResult only the lowercase key while the list keeps the fast
// path) breaks the parity this test pins.
func TestUploadInstallResultR2_JSONFrontMatterVersionParity(t *testing.T) {
	for _, tc := range []struct {
		name        string
		frontmatter string
	}{
		{
			name:        "capitalized_Version_key",
			frontmatter: `{"name": "1573r2-jsonver", "description": "Use when a JSON front matter version parity test needs a skill.", "Version": "2.3.4"}`,
		},
		{
			name:        "lowercase_version_key",
			frontmatter: `{"name": "1573r2-jsonver", "description": "Use when a JSON front matter version parity test needs a skill.", "version": "2.3.4"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := "---\n" + tc.frontmatter + "\n---\n\nBody.\n"
			upload := filepath.Join(t.TempDir(), "1573r2-jsonver.md")
			require.NoError(t, os.WriteFile(upload, []byte(content), 0o600))
			stagingRoot := t.TempDir()
			slug, stagedDir, err := StageUploadedSkill(upload, stagingRoot)
			require.NoError(t, err, "the JSON-shaped frontmatter is accepted by the content check")
			require.Equal(t, "1573r2-jsonver", slug)

			result, err := UploadInstallResult(stagedDir)
			require.NoError(t, err)
			require.NotNil(t, result)

			// The list-side label comes from the loader's own parser — the
			// same rules GET /skills reads through (its wire mapping keeps
			// s.Version verbatim and falls back to "0.0.0" only when empty).
			raw, err := os.ReadFile(filepath.Join(stagedDir, "SKILL.md"))
			require.NoError(t, err)
			loader := NewSkillsLoader(t.TempDir(), t.TempDir(), "")
			listed := loader.parseSkillMetadata(filepath.Join(stagedDir, "SKILL.md"), raw)

			assert.Equal(t, "2.3.4", result.Version,
				"the upload result must carry the declared version label; got %q", result.Version)
			assert.Equal(t, "2.3.4", listed.Version,
				"the skill list must carry the declared version label; got %q", listed.Version)
			assert.Equal(t, listed.Version, result.Version,
				"the upload result and the skill list must read the same label (upload %q vs list %q)",
				result.Version, listed.Version)
		})
	}
}

// r2AssertTypedRefusal is the staging-half oracle shared by every
// input-originated row: a typed ErrUploadRefused whose reason names the rule
// (any of ruleWords) and the offending entry (when one applies), never content
// or a server path, with nothing left staged.
func r2AssertTypedRefusal(t *testing.T, err error, stagingRoot, entryName string, ruleWords, contentMarkers []string) {
	t.Helper()
	require.Error(t, err, "the bad upload must be refused")
	require.ErrorIs(t, err, ErrUploadRefused,
		"the staging fault must be a typed refusal (ErrUploadRefused), not a raw error; got %q", err)

	reason := err.Error()
	require.NotEmpty(t, reason)
	if entryName != "" {
		assert.Contains(t, reason, entryName,
			"the refusal reason must name the offending entry (issue #1573)")
	}
	assert.True(t, refusal1573MentionsAny(reason, ruleWords),
		"the refusal reason must name the broken rule (any of %v); got %q", ruleWords, reason)
	for _, marker := range contentMarkers {
		assert.NotContains(t, reason, marker,
			"the refusal reason must never carry file content (issue #1573)")
	}
	assert.NotContains(t, reason, stagingRoot,
		"the refusal reason must never disclose the server staging path")
	left, readErr := os.ReadDir(stagingRoot)
	require.NoError(t, readErr)
	assert.Empty(t, left, "a refused upload leaves nothing staged")
}

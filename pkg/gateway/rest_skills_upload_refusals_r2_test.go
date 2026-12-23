package gateway

// #1963 backend tests round 2 (test author lane, GLM; brief be-tests-r2).
// These are the ten extra refusal cases the independent code check left OPEN
// (checker-be-code-report-v1.md section 6, rows 1-10) at the gateway oracle:
// every input-originated refusal answers the contract's 400BadRequest with the
// rule and the offending entry (never file content, never a server path),
// writes EXACTLY ONE matching refused skill.write audit entry, and leaves
// nothing staged or installed. The staging-classification half of the same
// rows is pinned in pkg/skills/upload_refusals_r2_test.go.
//
// Row 10 exists because the round-1 audit tests used
// assert.GreaterOrEqual(refused, 1): the checker's duplicate-audit overlay
// emitted twice and every selected test still passed. Every refusal oracle
// here counts refused entries with require.Len(..., 1) instead.
//
// F1 (checker report section 4): under strict ZIP-path checking
// (GODEBUG=zipinsecurepath=0) the traversal archive must give the SAME typed
// refusal as under the default — 400, one audit line, the entry name kept.
// RED on this head: today the strict open error escapes StageUploadedSkill as
// a raw error and the gateway answers 502 with no audit entry.
//
// F3 (checker report section 4): an accepted JSON-shaped frontmatter
// declaring a version must carry the SAME label in the review, the install
// answer and the skill list. RED on this head for the capitalized "Version"
// key: the loader's JSON fast path reads it (case-insensitive) as 2.3.4 while
// the upload result loses it, so review/install fall back to 0.0.0 beside a
// list that says 2.3.4.
//
// Row 8 pins the storage-fault side: 502 with the fixed client text, ZERO
// refused audit entries, no residue — with fixtures that are deterministic
// under root, not permission checks: an occupied staging path, a skills root
// occupied by an ordinary file (a create fault), and a stored upload that
// vanishes before the stage reads it (checker C3).
//
// Fix round (be-tests-fix, checker-be-diff-report-v1.md section 3): C1 — the
// no-residue helper checks the installed slug on EVERY staging state and two
// controls prove it; C2 — the row-5 rule oracle requires the rule meaning
// (folder/directory plus must-be-a-file), not just the entry name; C3 — rows
// 8 and 9 gained the missing variants; boundary — the budget expectations use
// the spec's fixed 50 MiB, not the production constant.
//
// Out of scope by brief: F2 (the accepted `latest` label) and F4 (the
// later-content-check refusal audit) wait for a CA ruling; no test here pins
// either. Direct installs are used for refusals because staging precedes the
// trust gate (same shape as the round-1 tests); the version-parity and
// aggregate-success rows go through the review-then-install chain the screen
// uses, so an UNVERIFIED upload can install at all.

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// r2SetStrictZipPaths turns on strict ZIP-path checking for this test only
// (archive/zip reads the setting dynamically; the pinned toolchain's own zip
// tests drive it with t.Setenv).
func r2SetStrictZipPaths(t *testing.T) {
	t.Helper()
	strict := "zipinsecurepath=0"
	if cur := os.Getenv("GODEBUG"); cur != "" {
		strict = cur + ",zipinsecurepath=0"
	}
	t.Setenv("GODEBUG", strict)
}

// r2WireAudit points BOTH production seams of the skills audit trail at one
// real logger in a temp dir — skills.SetAuditLogger (production-wired in
// pkg/tools/resolvepath.go) and restAPI.auditor — so the test observes the
// refusal whichever seam emits it. Cleanup restores the skills global to nil
// (no test in this package relies on it being set).
func r2WireAudit(t *testing.T, api *restAPI) string {
	t.Helper()
	auditDir := t.TempDir()
	logger, err := audit.NewLogger(audit.LoggerConfig{Dir: auditDir, RetentionDays: 1})
	require.NoError(t, err)
	t.Cleanup(func() { _ = logger.Close() })
	skills.SetAuditLogger(logger)
	t.Cleanup(func() { skills.SetAuditLogger(nil) })
	api.auditor = logger
	return auditDir
}

// r2RefusedEntries returns the refused skill.write entries only.
func r2RefusedEntries(entries []capturedAuditEntry1573) []capturedAuditEntry1573 {
	out := make([]capturedAuditEntry1573, 0, len(entries))
	for _, e := range entries {
		if e.Event == "skill.write" && e.Decision == audit.DecisionSkillRefused {
			out = append(out, e)
		}
	}
	return out
}

// r2ResidueFindings reports every residue problem the no-residue oracle
// hunts: residual staged children, an unreadable staging state, and — checked
// on EVERY path, whatever state the staging root is in (checker finding C1) —
// an installed skill under the upload's slug. Empty means clean.
func r2ResidueFindings(t *testing.T, api *restAPI, slug string) []string {
	t.Helper()
	var findings []string
	staged, readErr := os.ReadDir(filepath.Join(api.homePath, "skills", ".staging"))
	switch {
	case readErr == nil:
		if len(staged) > 0 {
			findings = append(findings, fmt.Sprintf("staging left %d children", len(staged)))
		}
	case errors.Is(readErr, os.ErrNotExist), errors.Is(readErr, syscall.ENOTDIR):
		// No staging directory (or not a directory at all): no staged child
		// can exist. The installed check below still runs (checker C1).
	default:
		findings = append(findings, fmt.Sprintf("reading staging: %v", readErr))
	}
	_, statErr := os.Stat(filepath.Join(api.homePath, "skills", slug))
	switch {
	case statErr == nil:
		findings = append(findings, fmt.Sprintf("an installed skill was left under the upload's slug %q", slug))
	case errors.Is(statErr, os.ErrNotExist), errors.Is(statErr, syscall.ENOTDIR):
		// Nothing installed. ENOTDIR counts as nothing installed: no skill
		// can sit under a non-directory (the row-8 occupied-root fixtures).
	default:
		findings = append(findings, fmt.Sprintf("stat installed slug: %v", statErr))
	}
	return findings
}

// r2AssertNoResidue pins "no installed change and no residual staged child"
// through r2ResidueFindings: the staging root is empty (or absent/not a
// directory) and no skill was installed under the upload's slug — the
// installed slug is checked on EVERY staging state (checker finding C1),
// because a rejected upload could leave an installed skill behind while
// leaving no staging directory, and an early return would accept exactly
// that.
func r2AssertNoResidue(t *testing.T, api *restAPI, slug string) {
	t.Helper()
	findings := r2ResidueFindings(t, api, slug)
	require.Empty(t, findings, "no residue may be left behind; found: %v", findings)
}

// TestR2NoResidueHelper1573_InstalledSlugCheckedInEveryStagingState (checker
// finding C1): the residue oracle must report a planted installed skill
// whatever state the staging root is in — PRESENT, ABSENT, or NOT A
// DIRECTORY. The two last states are the ones the original helper
// early-returned on (its demonstrated false green).
// Mutant (the C1 blind spot): making the installed-slug check conditional on
// the staging read succeeding — the original helper's early-return flaw —
// makes the staging_absent and staging_is_a_regular_file controls stop
// reporting the planted residue and this test fail.
func TestR2NoResidueHelper1573_InstalledSlugCheckedInEveryStagingState(t *testing.T) {
	const slug = "1573r2-residue"
	installedFinding := fmt.Sprintf("an installed skill was left under the upload's slug %q", slug)
	for _, tc := range []struct {
		name  string
		stage func(t *testing.T, staging string)
	}{
		{
			name:  "staging_present_and_empty",
			stage: func(t *testing.T, staging string) { require.NoError(t, os.MkdirAll(staging, 0o755)) },
		},
		{
			name:  "staging_absent",
			stage: func(t *testing.T, staging string) { require.NoError(t, os.RemoveAll(staging)) },
		},
		{
			name: "staging_is_a_regular_file",
			stage: func(t *testing.T, staging string) {
				require.NoError(t, os.RemoveAll(staging))
				require.NoError(t, os.WriteFile(staging, []byte("occupied by an ordinary file"), 0o600))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
			installed := filepath.Join(api.homePath, "skills", slug)
			require.NoError(t, os.MkdirAll(installed, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(installed, "SKILL.md"), []byte("planted installed residue"), 0o644))
			staging := filepath.Join(api.homePath, "skills", ".staging")
			tc.stage(t, staging)

			findings := r2ResidueFindings(t, api, slug)
			require.Contains(t, findings, installedFinding,
				"the residue oracle must report the planted installed skill whatever the staging state is (checker C1); staging state: %s; findings: %v",
				tc.name, findings)
		})
	}
}

// r2AssertRefusalHTTP is the complete gateway oracle for one input-originated
// refusal: 400 with the rule and offending entry (never content, never a
// server path), EXACTLY ONE matching refused skill.write audit entry whose
// reason is content-safe, and no staging/installed residue. auditDir is the
// dir r2WireAudit wired; fileName is the upload's stored name (the audit's
// slug is its base without extension).
func r2AssertRefusalHTTP(t *testing.T, w *httptest.ResponseRecorder, api *restAPI, auditDir, fileName, entryName string, ruleWords, markers []string) {
	t.Helper()
	slug := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	body := w.Body.String()

	assert.Equal(t, http.StatusBadRequest, w.Code,
		"a bad upload is the caller's mistake and must answer 400, not 502; body: %s", body)
	assert.NotContains(t, body, "could not stage skill",
		"the generic staging-failure text must not surface for a refused upload")
	assert.NotContains(t, body, "server storage or configuration failed",
		"a refused upload is not a server fault")
	assert.NotContains(t, body, api.homePath,
		"the answer must never disclose a server path")

	var resp struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), "body: %s", body)
	require.NotEmpty(t, resp.Error, "the refusal must carry a reason; body: %s", body)
	if entryName != "" {
		assert.Contains(t, resp.Error, entryName,
			"the refusal reason must name the offending entry (issue #1573)")
	}
	assert.True(t, refusal1573MentionsAny(resp.Error, ruleWords),
		"the refusal reason must name the broken rule (any of %v); got %q", ruleWords, resp.Error)
	for _, marker := range markers {
		assert.NotContains(t, resp.Error, marker,
			"the refusal reason must never carry file content (issue #1573)")
	}

	// EXACTLY ONE refused skill.write entry, matching this refusal (the
	// duplicate-audit mutant must fail here, not slip through a >=1 check).
	entries := refusal1573ReadAudit(t, auditDir)
	refused := r2RefusedEntries(entries)
	require.Len(t, refused, 1,
		"a refusal writes EXACTLY ONE refused skill.write entry; audit held %d entries: %v",
		len(entries), refusal1573RawList(entries))
	e := refused[0]
	assert.Equal(t, "rest-install", e.Tool,
		"the refusal is attributed to the install tool; raw: %s", e.raw)
	require.NotNil(t, e.Details, "the refused entry carries its details; raw: %s", e.raw)
	assert.Equal(t, "install", e.Details["kind"], "raw: %s", e.raw)
	assert.Equal(t, "refused", e.Details["outcome"], "raw: %s", e.raw)
	assert.Equal(t, slug, e.Details["slug"],
		"the refusal must be attributed to the upload's skill id; raw: %s", e.raw)
	reason, _ := e.Details["reason"].(string)
	require.NotEmpty(t, reason, "the refused entry must carry the reason; raw: %s", e.raw)
	if entryName != "" {
		assert.Contains(t, reason, entryName,
			"the audit reason must name the offending entry (issue #1573)")
	}
	assert.True(t, refusal1573MentionsAny(reason, ruleWords),
		"the audit reason must name the broken rule (any of %v); got %q", ruleWords, reason)
	for _, marker := range markers {
		assert.NotContains(t, reason, marker,
			"the audit entry must never carry file content (issue #1573)")
	}
	assert.NotContains(t, reason, api.homePath,
		"the audit reason must never disclose a server path")

	r2AssertNoResidue(t, api, slug)
}

// r2AssertRootInstructionFileRule is the row-5 rule oracle (checker finding
// C2): the reason must carry the offending entry AND the rule meaning as two
// separate facts — that the root instruction sits in a FOLDER (or directory)
// and MUST be a FILE — never the entry name standing in for the broken rule.
// A refusal whose whole text is the entry name fails here.
func r2AssertRootInstructionFileRule(t *testing.T, where, reason string) {
	t.Helper()
	assert.Contains(t, reason, "SKILL.md", where+" must name the offending entry; got %q", reason)
	assert.True(t, refusal1573MentionsAny(reason, []string{"folder", "directory"}),
		where+" must say the root instruction sits in a folder/directory; got %q", reason)
	assert.Contains(t, reason, "file", where+" must say the root instruction must be a file; got %q", reason)
	assert.Contains(t, reason, "must", where+" must state the requirement, not just the entry; got %q", reason)
}

// --- byte-surgery fixtures (corrupt / truncated last entry) ------------------

// r2CorruptLastEntryData flips one byte inside the LAST entry's compressed
// data (the byte at cd-80 is compressed payload: the last entry streams a
// multi-hundred-byte body, and only its trailing data descriptor sits closer
// to the central directory). The deterministic flip yields a corrupt flate
// stream or a CRC mismatch — both are the archive's own bytes.
func r2CorruptLastEntryData(t *testing.T, zipBytes []byte) []byte {
	t.Helper()
	cd := bytes.LastIndex(zipBytes, []byte("PK\x01\x02"))
	require.GreaterOrEqual(t, cd, 200, "fixture too small for a mid-data flip")
	out := bytes.Clone(zipBytes)
	out[cd-80] ^= 0xFF
	return out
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

// --- streamed fixtures for the aggregate rows -------------------------------

// r2Cyclic repeats a small buffer forever, so a bounded copy can stream a
// multi-megabyte entry body without holding it in memory.
type r2Cyclic struct {
	buf []byte
	off int
}

func newR2Cyclic(fill byte) *r2Cyclic {
	return &r2Cyclic{buf: bytes.Repeat([]byte{fill}, 4096)}
}

func (c *r2Cyclic) Read(p []byte) (int, error) {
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

// r2BuildBigZip builds the ordered entries, streaming each body so the test
// never holds more than a few KiB of entry content (the 50 MiB exists only
// expanded, inside the extractor's bounded copy).
func r2BuildBigZip(t *testing.T, entries []r2BigEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		mode := e.mode
		if mode == 0 {
			mode = 0o644
		}
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(mode)
		w, err := zw.CreateHeader(h)
		require.NoError(t, err)
		if e.body != nil {
			_, err = w.Write(e.body)
			require.NoError(t, err)
			continue
		}
		_, err = io.CopyN(w, newR2Cyclic(e.fill), e.size)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// r2SpecPackageBudgetBytes is the SPEC's 50 MiB upload-package budget
// (checker rows 6 and 9), pinned as an independent constant ON PURPOSE: an
// expectation derived from skills.MaxUploadedSkillPackageBytes would scale
// with any production change instead of catching it (the checker's additional
// static limitation). A production limit moved to 51 MiB fails these tests.
const r2SpecPackageBudgetBytes = 50 * 1024 * 1024

// r2AggregateRows sizes the aggregate-boundary fixtures: instruction bytes
// count into the expanded total, twelve fixed 4 MiB assets keep every asset
// below the per-entry ceiling, and the filler carries the exact delta to the
// 50 MiB package budget.
func r2AggregateRows() []struct {
	name       string
	filler     int64
	overBudget bool
} {
	const budget = r2SpecPackageBudgetBytes
	mdLen := int64(len(gatewaySkillMDFor1573("1573r2-agg")))
	fixed := int64(12) * 4 * 1024 * 1024
	return []struct {
		name       string
		filler     int64
		overBudget bool
	}{
		{name: "budget_minus_one_installs", filler: budget - fixed - mdLen - 1},
		{name: "budget_equal_installs", filler: budget - fixed - mdLen},
		{name: "budget_plus_one_refused", filler: budget - fixed - mdLen + 1},
		{name: "over_budget_13x4mib_refused", filler: 4 * 1024 * 1024, overBudget: true},
	}
}

func r2BuildAggregateZip(t *testing.T, filler int64, overBudget bool) []byte {
	// The instruction carries REAL markdown: on the success rows it must pass
	// the staged-instruction check, and its bytes count into the budget.
	entries := []r2BigEntry{
		{name: "SKILL.md", body: []byte(gatewaySkillMDFor1573("1573r2-agg"))},
	}
	for i := 1; i <= 12; i++ {
		entries = append(entries, r2BigEntry{name: fmt.Sprintf("1573r2-agg-%02d.bin", i), size: 4 * 1024 * 1024, fill: 'x'})
	}
	if overBudget {
		entries = append(entries, r2BigEntry{name: "1573r2-agg-13.bin", size: 4 * 1024 * 1024, fill: 'x'})
	} else {
		entries = append(entries, r2BigEntry{name: "1573r2-agg-fill.bin", size: filler, fill: 'f'})
	}
	return r2BuildBigZip(t, entries)
}

// --- row 10 fixtures: the five core bad ZIPs plus representative extras -----

// r2CoreBadZipFixtures returns the five round-1 archive fault classes with
// their oracle fields, plus the corrupt-entry and truncated-data extras.
func r2CoreBadZipFixtures(t *testing.T) []struct {
	name      string
	fileName  string
	data      []byte
	entryName string
	ruleWords []string
	markers   []string
} {
	truncAsset := strings.Repeat("1573r2-trunc-content-secretabcdefghij", 200)
	type fixtureRow = struct {
		name      string
		fileName  string
		data      []byte
		entryName string
		ruleWords []string
		markers   []string
	}
	fixtures := append(make([]fixtureRow, 0, 7), []fixtureRow{
		{
			name:     "path_traversal_entry",
			fileName: "1573r2-r10-trav.zip",
			data: uat2BuildZip(t, []uat2ZipEntry{
				{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-r10-trav")},
				{name: "../1573r2-escape.txt", mode: 0o644, body: refusal1573TraversalPayload},
			}),
			entryName: "../1573r2-escape.txt",
			ruleWords: []string{"path", "unsafe", "escape", "traversal", "outside"},
			markers:   []string{refusal1573TraversalPayload},
		},
		{
			name:     "oversized_entry",
			fileName: "1573r2-r10-big.zip",
			data: func() []byte {
				body := strings.Repeat("x", refusal1573PerEntryLimit+1-len(refusal1573OversizeMarker)) + refusal1573OversizeMarker
				return uat2BuildZip(t, []uat2ZipEntry{
					{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-r10-big")},
					{name: "1573r2-r10-big.bin", mode: 0o644, body: body},
				})
			}(),
			entryName: "1573r2-r10-big.bin",
			ruleWords: []string{"large", "size", "bytes", "exceed", "limit"},
			markers:   []string{refusal1573OversizeMarker},
		},
		{
			name:     "symlink_entry",
			fileName: "1573r2-r10-sym.zip",
			data: uat2BuildZip(t, []uat2ZipEntry{
				{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-r10-sym")},
				{name: "1573r2-r10-sym", mode: fs.ModeSymlink | 0o777, body: refusal1573SymlinkTarget},
			}),
			entryName: "1573r2-r10-sym",
			ruleWords: []string{"symlink", "symbolic", "link"},
			markers:   []string{refusal1573SymlinkTarget},
		},
		{
			name:      "malformed_zip",
			fileName:  "1573r2-r10-broken.zip",
			data:      []byte(refusal1573BrokenMagic + " — not a zip archive at all"),
			entryName: "",
			ruleWords: []string{"zip", "invalid", "archive", "read"},
			markers:   []string{refusal1573BrokenMagic},
		},
		{
			name:     "too_many_entries",
			fileName: "1573r2-r10-many.zip",
			data: func() []byte {
				entries := make([]uat2ZipEntry, 0, skills.MaxUploadedSkillArchiveEntries+1)
				entries = append(entries, uat2ZipEntry{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-r10-many")})
				for i := 1; i <= skills.MaxUploadedSkillArchiveEntries; i++ {
					entries = append(entries, uat2ZipEntry{name: fmt.Sprintf("assets/%04d.txt", i), mode: 0o644, body: "x"})
				}
				return uat2BuildZip(t, entries)
			}(),
			entryName: "",
			ruleWords: []string{"entries", "entry", "many", "limit", "files"},
			markers:   nil,
		},
	}...)
	// The corrupt-entry and truncated-data extras need byte surgery after the
	// plain build, so they are appended here.
	corrupt := uat2BuildZip(t, []uat2ZipEntry{
		{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-r10-corrupt")},
		{name: "1573r2-r10-asset.bin", mode: 0o644, body: truncAsset},
	})
	fixtures = append(fixtures, struct {
		name      string
		fileName  string
		data      []byte
		entryName string
		ruleWords []string
		markers   []string
	}{
		name:      "corrupt_entry",
		fileName:  "1573r2-r10-corrupt.zip",
		data:      r2CorruptLastEntryData(t, corrupt),
		entryName: "1573r2-r10-asset.bin",
		ruleWords: []string{"read", "extract", "corrupt", "invalid", "checksum", "zip"},
		markers:   []string{"1573r2-trunc-content-secret"},
	})
	trunc := uat2BuildZip(t, []uat2ZipEntry{
		{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-r10-trunc")},
		{name: "1573r2-r10-asset.bin", mode: 0o644, body: truncAsset},
	})
	fixtures = append(fixtures, struct {
		name      string
		fileName  string
		data      []byte
		entryName string
		ruleWords []string
		markers   []string
	}{
		name:      "truncated_entry_data",
		fileName:  "1573r2-r10-truncdata.zip",
		data:      r2TruncateLastEntryData(t, trunc),
		entryName: "1573r2-r10-asset.bin",
		ruleWords: []string{"read", "extract", "unexpected", "eof", "corrupt", "invalid", "zip"},
		markers:   []string{"1573r2-trunc-content-secret"},
	})
	return fixtures
}

// --- rows 1-7: the complete gateway oracle per case --------------------------

// TestInstallSkill1573_CorruptEntry400AuditedAndCleaned (checker row 1): a
// valid instruction followed by a compressed asset corrupted mid-stream
// answers 400 with the entry named, exactly one refused audit entry, and no
// residue after the partial extraction.
// Mutant: dropping zip.ErrChecksum (or the flate CorruptInputError arm) from
// utils' isCorruptZip turns this into a 502 and fails the test.
func TestInstallSkill1573_CorruptEntry400AuditedAndCleaned(t *testing.T) {
	data := uat2BuildZip(t, []uat2ZipEntry{
		{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-corrupt")},
		{name: "1573r2-asset.bin", mode: 0o644, body: strings.Repeat("1573r2-corrupt-content-secretabcdefghij", 200)},
	})
	api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
	auditDir := r2WireAudit(t, api)
	w := uat2InstallNamed(t, api, "1573r2-corrupt.zip", r2CorruptLastEntryData(t, data), nil)
	r2AssertRefusalHTTP(t, w, api, auditDir, "1573r2-corrupt.zip", "1573r2-asset.bin",
		[]string{"read", "extract", "corrupt", "invalid", "checksum", "zip"},
		[]string{"1573r2-corrupt-content-secret"})
}

// TestInstallSkill1573_FileDirectoryCollision400AuditedAndCleaned (checker row
// 2): a name wanted as a file and a folder in either order answers 400 with a
// safe entry-based reason — never the raw server PathError.
// Mutant: dropping ENOTDIR/EISDIR from utils' entryPathError turns both
// subtests into 502s.
func TestInstallSkill1573_FileDirectoryCollision400AuditedAndCleaned(t *testing.T) {
	for _, tc := range []struct {
		name    string
		entries []uat2ZipEntry
	}{
		{
			name: "file_then_child",
			entries: []uat2ZipEntry{
				{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-clash")},
				{name: "1573r2-clash", mode: 0o644, body: "1573r2-clash-content-secret"},
				{name: "1573r2-clash/child.txt", mode: 0o644, body: "1573r2-clash-content-secret"},
			},
		},
		{
			name: "child_then_file",
			entries: []uat2ZipEntry{
				{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-clash")},
				{name: "1573r2-clash/child.txt", mode: 0o644, body: "1573r2-clash-content-secret"},
				{name: "1573r2-clash", mode: 0o644, body: "1573r2-clash-content-secret"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
			auditDir := r2WireAudit(t, api)
			w := uat2InstallNamed(t, api, "1573r2-clash.zip", uat2BuildZip(t, tc.entries), nil)
			r2AssertRefusalHTTP(t, w, api, auditDir, "1573r2-clash.zip", "1573r2-clash",
				[]string{"path", "cannot", "created", "entry"},
				[]string{"1573r2-clash-content-secret"})
		})
	}
}

// TestInstallSkill1573_LongEntryLabelIsBounded (checker row 3): the label the
// refusal carries for an entry name is the normalized first 200 bytes plus
// "..." — quoted, valid UTF-8, never the full overlong suffix — through both
// the filesystem-independent symlink rule and an impossible 400-byte disk
// component.
// Mutant: changing utils' maxEntryLabelBytes (or dropping its ToValidUTF8)
// moves or breaks the cut this test pins.
func TestInstallSkill1573_LongEntryLabelIsBounded(t *testing.T) {
	const cut = 200
	for _, tc := range []struct {
		name      string
		entryName string
		label     string
		full      bool
	}{
		{name: "ascii_199_full_label", entryName: strings.Repeat("a", 199), label: strings.Repeat("a", 199), full: true},
		{name: "ascii_200_full_label", entryName: strings.Repeat("a", 200), label: strings.Repeat("a", 200), full: true},
		{name: "ascii_201_cut_at_200", entryName: strings.Repeat("a", 201), label: strings.Repeat("a", cut) + "...", full: false},
		{name: "multibyte_cut_at_200", entryName: strings.Repeat("a", 199) + "\U0001F3AFtail", label: strings.Repeat("a", 199) + "...", full: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := uat2BuildZip(t, []uat2ZipEntry{
				{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-label")},
				{name: tc.entryName, mode: fs.ModeSymlink | 0o777, body: "/etc/1573r2-label-target"},
			})
			api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
			auditDir := r2WireAudit(t, api)
			w := uat2InstallNamed(t, api, "1573r2-label.zip", data, nil)
			r2AssertRefusalHTTP(t, w, api, auditDir, "1573r2-label.zip", tc.label,
				[]string{"symlink", "symbolic", "link"},
				[]string{"/etc/1573r2-label-target"})
			// The bounded label must arrive quoted in the client answer, and
			// the full overlong name must not leak anywhere in it.
			var resp struct {
				Error string `json:"error"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			assert.Contains(t, resp.Error, `"`+tc.label+`"`,
				"the bounded label must stay inside quotes in the answer")
			if !tc.full {
				assert.NotContains(t, w.Body.String(), tc.entryName,
					"the answer must not leak the full overlong name")
				assert.NotContains(t, w.Body.String(), "tail",
					"the answer must not leak the name's suffix")
			}
		})
	}

	t.Run("impossible_component_enametoolong", func(t *testing.T) {
		longName := strings.Repeat("d", 400)
		data := uat2BuildZip(t, []uat2ZipEntry{
			{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-longname")},
			{name: longName, mode: 0o644, body: "x"},
		})
		api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
		auditDir := r2WireAudit(t, api)
		w := uat2InstallNamed(t, api, "1573r2-longname.zip", data, nil)
		r2AssertRefusalHTTP(t, w, api, auditDir, "1573r2-longname.zip",
			strings.Repeat("d", cut)+"...",
			[]string{"path", "cannot", "created"}, nil)
	})
}

// TestInstallSkill1573_NulEntryName400AuditedAndCleaned (checker row 4): a NUL
// byte in an entry name answers 400 with the SAFELY ESCAPED name — never a raw
// control character, never a storage-path disclosure — one audit entry, no
// residue.
// Mutant: formatting the label with %s instead of %q in utils' entryPathError
// puts the raw NUL into the answer and fails this test.
func TestInstallSkill1573_NulEntryName400AuditedAndCleaned(t *testing.T) {
	data := uat2BuildZip(t, []uat2ZipEntry{
		{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-nul")},
		{name: "1573r2-bad\x00name.txt", mode: 0o644, body: "1573r2-nul-content-secret"},
	})
	api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
	auditDir := r2WireAudit(t, api)
	w := uat2InstallNamed(t, api, "1573r2-nul.zip", data, nil)
	// The reason carries the ESCAPED name, so the oracle's entry name is the
	// escaped form.
	r2AssertRefusalHTTP(t, w, api, auditDir, "1573r2-nul.zip", `1573r2-bad\x00name.txt`,
		[]string{"path", "cannot", "created"}, []string{"1573r2-nul-content-secret"})
	assert.NotContains(t, w.Body.String(), "\x00",
		"the answer must never carry the raw control byte")
	assert.NotContains(t, w.Body.String(), "1573r2-badname.txt",
		"the answer must keep the NUL visible as an escape, not drop it")
}

// TestInstallSkill1573_RootInstructionDirectory400AuditedAndCleaned (checker
// row 5): an explicit SKILL.md/ directory entry (with a child under it)
// answers 400 with a reason that says the root instruction must be a file —
// the entry AND the rule meaning, checked separately (checker C2).
// Mutants: deleting the IsDir branch in validateStagedZipInstruction turns
// the read failure into a raw storage error (502, no audit) and fails this
// test; collapsing the message to the entry name alone (refuseUpload("SKILL.md"))
// fails r2AssertRootInstructionFileRule below.
func TestInstallSkill1573_RootInstructionDirectory400AuditedAndCleaned(t *testing.T) {
	data := uat2BuildZip(t, []uat2ZipEntry{
		{name: "SKILL.md/", mode: fs.ModeDir | 0o755},
		{name: "SKILL.md/inner.txt", mode: 0o644, body: "1573r2-rootdir-content-secret"},
	})
	api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
	auditDir := r2WireAudit(t, api)
	w := uat2InstallNamed(t, api, "1573r2-rootdir.zip", data, nil)
	r2AssertRefusalHTTP(t, w, api, auditDir, "1573r2-rootdir.zip", "SKILL.md",
		[]string{"folder", "file"}, []string{"1573r2-rootdir-content-secret"})

	// C2: the entry name alone must not satisfy the rule oracle — both the
	// client answer and the audit reason must explain the broken rule.
	var resp struct {
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), "body: %s", w.Body.String())
	r2AssertRootInstructionFileRule(t, "the client answer", resp.Error)
	for _, refused := range r2RefusedEntries(refusal1573ReadAudit(t, auditDir)) {
		reason, _ := refused.Details["reason"].(string)
		r2AssertRootInstructionFileRule(t, "the audit reason", reason)
	}
}

// TestInstallSkill1573_AggregateExpansion400AuditedAndCleaned (checker row 6):
// thirteen 4 MiB assets — every one below the per-entry ceiling — over the 50
// MiB package budget answer 400 (rule, one audit, no residue), and the exact
// total-budget boundaries (instruction bytes counted) split refusal from a
// successful install at ±1 byte. Bodies are streamed: the 50 MiB exists only
// expanded, inside the extractor's bounded copy.
// Mutant: changing MaxUploadedSkillPackageBytes moves the boundary the
// plus-one/over-budget rows pin; skipping the aggregate check fails the
// refusal rows.
func TestInstallSkill1573_AggregateExpansion400AuditedAndCleaned(t *testing.T) {
	for _, row := range r2AggregateRows() {
		t.Run(row.name, func(t *testing.T) {
			data := r2BuildAggregateZip(t, row.filler, row.overBudget)
			api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
			auditDir := r2WireAudit(t, api)

			if strings.HasSuffix(row.name, "_refused") {
				w := uat2InstallNamed(t, api, "1573r2-agg.zip", data, nil)
				r2AssertRefusalHTTP(t, w, api, auditDir, "1573r2-agg.zip", "",
					[]string{"expanded", "size", "exceed", "bytes", "limit"}, nil)
				return
			}
			// budget_minus_one_installs / budget_equal_installs: the archive
			// is exactly inside the budget and must install.
			w := r2ReviewThenInstallData(t, api, "1573r2-agg.zip", data)
			require.Equal(t, http.StatusOK, w.Code,
				"an archive exactly within the budget must install; body: %s", w.Body.String())
			r2AssertInstalled(t, api, "1573r2-agg")
			// The success wrote no refused audit entry.
			refused := r2RefusedEntries(refusal1573ReadAudit(t, auditDir))
			assert.Empty(t, refused, "a successful install writes no refused audit entry: %v", refusal1573RawList(refused))
		})
	}
}

// r2ReviewThenInstallData stages an upload through the review and publishes
// it with the review_id (the chain the screen uses, so an UNVERIFIED upload
// can install under the default trust).
func r2ReviewThenInstallData(t *testing.T, api *restAPI, fileName string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	ref := uat2StoreUpload(t, api, fileName, data)
	rv := uat2PostSkills(t, api, "/api/v1/skills/install/review", map[string]any{"upload_id": ref})
	require.Equal(t, http.StatusOK, rv.Code,
		"the archive opens an install review; body: %s", rv.Body.String())
	var review struct {
		ReviewID string `json:"review_id"`
	}
	require.NoError(t, json.Unmarshal(rv.Body.Bytes(), &review), "body: %s", rv.Body.String())
	require.NotEmpty(t, review.ReviewID, "body: %s", rv.Body.String())
	body, err := json.Marshal(map[string]any{"upload_id": ref, "review_id": review.ReviewID})
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodPost, "/api/v1/skills/install", bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.HandleSkills(w, r)
	return w
}

// r2AssertInstalled checks the skill is installed and listed under slug.
func r2AssertInstalled(t *testing.T, api *restAPI, slug string) {
	t.Helper()
	_, statErr := os.Stat(filepath.Join(api.homePath, "skills", slug))
	require.NoError(t, statErr, "the skill must be installed under its slug")
	w := httptest.NewRecorder()
	api.HandleSkills(w, httptest.NewRequest(http.MethodGet, "/api/v1/skills", nil))
	require.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())
	var listed []generated.Skill
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listed), "body: %s", w.Body.String())
	found := false
	for _, s := range listed {
		if s.Id == slug {
			found = true
		}
	}
	assert.True(t, found, "the installed skill must be listed; got %d skills", len(listed))
}

// TestInstallSkill1573_TruncatedAndEmptyZip400AuditedAndCleaned (checker row
// 7): a truncated central directory, an entry with cut compressed data, a
// zero-byte upload and a valid empty archive each answer 400 with the
// applicable safe rule, one audit entry, no residue.
// Mutant: removing io.ErrUnexpectedEOF (or zip.ErrFormat) from utils'
// isCorruptZip turns the truncation/zero-byte rows into 502s; deleting the
// os.ErrNotExist branch in validateStagedZipInstruction turns the
// empty-archive row raw.
func TestInstallSkill1573_TruncatedAndEmptyZip400AuditedAndCleaned(t *testing.T) {
	for _, tc := range []struct {
		name      string
		data      func(t *testing.T) []byte
		entryName string
		ruleWords []string
		markers   []string
	}{
		{
			name: "truncated_directory",
			data: func(t *testing.T) []byte {
				raw := uat2BuildZip(t, []uat2ZipEntry{
					{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-truncdir")},
				})
				require.Greater(t, len(raw), 60)
				return raw[:len(raw)-30]
			},
			entryName: "",
			ruleWords: []string{"zip", "invalid", "archive", "read"},
			markers:   nil,
		},
		{
			name: "truncated_entry_data",
			data: func(t *testing.T) []byte {
				raw := uat2BuildZip(t, []uat2ZipEntry{
					{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-truncdata")},
					{name: "1573r2-truncated-entry", mode: 0o644, body: strings.Repeat("1573r2-trunc-content-secretabcdefghij", 200)},
				})
				return r2TruncateLastEntryData(t, raw)
			},
			entryName: "1573r2-truncated-entry",
			ruleWords: []string{"read", "extract", "unexpected", "eof", "corrupt", "invalid", "zip"},
			markers:   []string{"1573r2-trunc-content-secret"},
		},
		{
			name:      "zero_byte_upload",
			data:      func(t *testing.T) []byte { return nil },
			entryName: "",
			ruleWords: []string{"zip", "invalid", "archive", "read"},
			markers:   nil,
		},
		{
			name: "valid_empty_archive",
			data: func(t *testing.T) []byte { return uat2BuildZip(t, nil) },
			// The staged folder holds no SKILL.md: the missing-root rule.
			entryName: "",
			ruleWords: []string{"SKILL.md", "root"},
			markers:   nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
			auditDir := r2WireAudit(t, api)
			w := uat2InstallNamed(t, api, "1573r2-trunc.zip", tc.data(t), nil)
			r2AssertRefusalHTTP(t, w, api, auditDir, "1573r2-trunc.zip", tc.entryName,
				tc.ruleWords, tc.markers)
		})
	}
}

// --- row 8: storage faults stay 502 without a refusal audit ------------------

// r2AssertStorageFault502 is the complete row-8 storage oracle (checker C3):
// 502 with the fixed client storage text, ZERO refused skill.write entries,
// and no residue — nothing installed under the upload's slug, no partial
// staged child.
func r2AssertStorageFault502(t *testing.T, w *httptest.ResponseRecorder, api *restAPI, auditDir, slug string) {
	t.Helper()
	body := w.Body.String()
	assert.Equal(t, http.StatusBadGateway, w.Code,
		"a server-side staging fault is not the caller's mistake; body: %s", body)
	assert.Contains(t, body, "could not stage skill",
		"the fixed staging-failure text must surface; body: %s", body)
	assert.Contains(t, body, "server storage or configuration failed",
		"the fixed client storage text must surface; body: %s", body)
	assert.NotContains(t, body, api.homePath,
		"the answer must never disclose a server path")

	entries := refusal1573ReadAudit(t, auditDir)
	refused := r2RefusedEntries(entries)
	assert.Empty(t, refused,
		"a storage fault writes NO refused audit entry; audit held: %v",
		refusal1573RawList(entries))

	r2AssertNoResidue(t, api, slug)
}

// TestInstallSkill1573_StorageFailuresStay502WithoutRefusalAudit (checker row
// 8): faults on the server's side of staging keep 502 with the fixed client
// storage text (no OS path), write ZERO refused audit entries and leave no
// partial staged child. All three fixtures are deterministic under root
// (checker C3): the staging path occupied by an ordinary regular file (a
// create fault), the skills ROOT itself occupied by an ordinary file (the
// staging parent cannot be created), and a stored upload that VANISHES after
// it was stored but before the stage reads it (a read fault — the same
// vanished-upload fault the staging layer pins, driven through the real
// media store).
// Mutants: mapping the storage branch through refuseUpload (or auditing raw
// errors in AuditUploadRefusal) turns every row into a 400/audited refusal;
// classifying the vanished upload's open failure as a refusal does the same
// for the vanished row — each fails the zero-refusal/502 oracle.
func TestInstallSkill1573_StorageFailuresStay502WithoutRefusalAudit(t *testing.T) {
	data := uat2BuildZip(t, []uat2ZipEntry{
		{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-storage")},
	})
	for _, tc := range []struct {
		name  string
		slug  string
		fault func(t *testing.T, api *restAPI, data []byte) *httptest.ResponseRecorder
		check func(t *testing.T, api *restAPI)
	}{
		{
			name: "staging_path_is_a_regular_file",
			slug: "1573r2-storage",
			fault: func(t *testing.T, api *restAPI, data []byte) *httptest.ResponseRecorder {
				staging := filepath.Join(api.homePath, "skills", ".staging")
				require.NoError(t, os.MkdirAll(filepath.Dir(staging), 0o755))
				require.NoError(t, os.WriteFile(staging, []byte("occupied by an ordinary file"), 0o600))
				return uat2InstallNamed(t, api, "1573r2-storage.zip", data, nil)
			},
			check: func(t *testing.T, api *restAPI) {
				// The occupied staging path itself is untouched: no partial
				// staged child appeared beside it.
				info, statErr := os.Stat(filepath.Join(api.homePath, "skills", ".staging"))
				require.NoError(t, statErr)
				assert.True(t, info.Mode().IsRegular(), "the staging path must stay the ordinary file it was")
			},
		},
		{
			name: "skills_dir_is_a_regular_file",
			slug: "1573r2-storagedir",
			fault: func(t *testing.T, api *restAPI, data []byte) *httptest.ResponseRecorder {
				skillsDir := filepath.Join(api.homePath, "skills")
				require.NoError(t, os.RemoveAll(skillsDir))
				require.NoError(t, os.WriteFile(skillsDir, []byte("occupied by an ordinary file"), 0o600))
				return uat2InstallNamed(t, api, "1573r2-storagedir.zip", data, nil)
			},
			check: func(t *testing.T, api *restAPI) {
				info, statErr := os.Stat(filepath.Join(api.homePath, "skills"))
				require.NoError(t, statErr)
				assert.True(t, info.Mode().IsRegular(), "the skills root must stay the ordinary file it was")
			},
		},
		{
			name: "stored_upload_vanishes_before_stage",
			slug: "1573r2-vanished",
			fault: func(t *testing.T, api *restAPI, data []byte) *httptest.ResponseRecorder {
				const fileName = "1573r2-vanished.zip"
				ref := uat2StoreUpload(t, api, fileName, data)
				stored, _, err := api.mediaStore.ResolveWithMeta(ref)
				require.NoError(t, err, "the stored upload must resolve while it exists")
				require.NoError(t, os.Remove(stored), "the stored upload must vanish before the stage reads it")
				// The vanished upload is installed with the SAME ref (no
				// re-store): the install request resolves it to the gone file.
				return uat2PostSkills(t, api, "/api/v1/skills/install", map[string]any{"upload_id": ref})
			},
			check: nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
			auditDir := r2WireAudit(t, api)
			w := tc.fault(t, api, data)
			r2AssertStorageFault502(t, w, api, auditDir, tc.slug)
			if tc.check != nil {
				tc.check(t, api)
			}
		})
	}
}

// --- row 9: the pre-existing 400 families now audited exactly once -----------

// TestInstallSkill1573_PreExisting400RefusalsAuditOnce (checker row 9): the
// refusal families that already answered 400 before this stream — invalid
// filename, unsupported extension, over-budget upload, invalid/empty
// instruction, no root instruction — must write EXACTLY ONE correctly
// attributed, content-safe refused audit entry on both the direct-install and
// the review route, and leave nothing behind. The non-empty INVALID
// instruction variants (checker C3) are in the table too: a declared-empty
// description, a description that merely restates the name, an over-limit
// description, an oversize SKILL.md — each a distinct, really-enforced
// staging rule (confirmed against the product by be-tests-fix-1-probes-v1).
// The over-budget row additionally pins the SPEC's 50 MiB budget in the
// client answer, so a production limit moved off the spec fails it.
// The later content-check refusal (checker finding F4) stays out of scope
// here by brief.
// Mutant: calling AuditUploadRefusal with a wrong slug (or twice) breaks the
// attribution/exact-one assertions below; moving the upload size limit past
// 50 MiB makes upload_over_package_limit stage instead of refusing.
func TestInstallSkill1573_PreExisting400RefusalsAuditOnce(t *testing.T) {
	overBudget := bytes.Repeat([]byte{0x61}, r2SpecPackageBudgetBytes+1)
	for _, tc := range []struct {
		name        string
		fileName    string
		data        []byte
		entryName   string
		ruleWords   []string
		markers     []string
		requireText []string
	}{
		{
			name:      "invalid_filename",
			fileName:  "1573r2-bad_slug.zip",
			data:      uat2BuildZip(t, []uat2ZipEntry{{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("whatever")}}),
			entryName: "",
			ruleWords: []string{"filename", "name", "valid", "skill id"},
			markers:   nil,
		},
		{
			name:      "unsupported_extension",
			fileName:  "1573r2-payload.json",
			data:      []byte(`{}`),
			entryName: "",
			ruleWords: []string{"unsupported", "type", "md", "zip"},
			markers:   nil,
		},
		{
			name:        "upload_over_package_limit",
			fileName:    "1573r2-toobig.md",
			data:        overBudget,
			entryName:   "",
			ruleWords:   []string{"exceed", "bytes", "limit", "size"},
			markers:     nil,
			requireText: []string{strconv.FormatInt(r2SpecPackageBudgetBytes, 10)},
		},
		{
			name:      "empty_instruction",
			fileName:  "1573r2-empty.zip",
			data:      uat2BuildZip(t, []uat2ZipEntry{{name: "SKILL.md", mode: 0o644, body: ""}}),
			entryName: "",
			ruleWords: []string{"empty", "SKILL.md", "invalid"},
			markers:   nil,
		},
		{
			name:     "no_root_instruction",
			fileName: "1573r2-wrapped.zip",
			data: uat2BuildZip(t, []uat2ZipEntry{
				{name: "1573r2-wrapped/SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-wrapped")},
			}),
			entryName: "",
			ruleWords: []string{"SKILL.md", "root"},
			markers:   nil,
		},
		// Non-empty INVALID instruction variants (checker C3), each a distinct
		// really-enforced staging rule — messages confirmed against the
		// product by be-tests-fix-1-probes-v1.log.txt.
		{
			name:     "instruction_description_declared_empty",
			fileName: "1573r2-desces.zip",
			data: uat2BuildZip(t, []uat2ZipEntry{{name: "SKILL.md", mode: 0o644, body: "---\nname: 1573r2-desces\ndescription:\n---\n\n# Title\n\n" +
				"Use when a declared-empty description refusal needs a body paragraph.\n"}}),
			entryName: "",
			ruleWords: []string{"description", "required", "empty"},
			markers:   nil,
		},
		{
			name:     "instruction_description_restates_name",
			fileName: "1573r2-descecho.zip",
			data: uat2BuildZip(t, []uat2ZipEntry{{name: "SKILL.md", mode: 0o644, body: "---\nname: 1573r2-descecho\n" +
				"description: 1573r2-descecho\n---\n\nBody.\n"}}),
			entryName: "",
			ruleWords: []string{"description", "restates", "name"},
			markers:   nil,
		},
		{
			name:     "instruction_description_too_long",
			fileName: "1573r2-desclong.zip",
			data: uat2BuildZip(t, []uat2ZipEntry{{name: "SKILL.md", mode: 0o644, body: "---\nname: 1573r2-desclong\ndescription: " +
				strings.Repeat("x", skills.MaxDescriptionLength+1) + "\n---\n\nBody.\n"}}),
			entryName: "",
			ruleWords: []string{"description", "exceeds", "limit"},
			markers:   nil,
		},
		{
			name:     "instruction_oversize_markdown",
			fileName: "1573r2-overmd.zip",
			data: uat2BuildZip(t, []uat2ZipEntry{{name: "SKILL.md", mode: 0o644, body: "---\nname: 1573r2-overmd\n" +
				"description: Use when an oversize instruction refusal needs a skill.\n---\n\n" +
				strings.Repeat("a", skills.MaxSkillMarkdownBytes)}}),
			entryName: "",
			ruleWords: []string{"exceeds", "maximum", "size"},
			markers:   nil,
		},
	} {
		for _, route := range []string{"direct_install", "review"} {
			t.Run(tc.name+"_"+route, func(t *testing.T) {
				api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
				auditDir := r2WireAudit(t, api)
				var w *httptest.ResponseRecorder
				if route == "direct_install" {
					w = uat2InstallNamed(t, api, tc.fileName, tc.data, nil)
				} else {
					ref := uat2StoreUpload(t, api, tc.fileName, tc.data)
					w = uat2PostSkills(t, api, "/api/v1/skills/install/review", map[string]any{"upload_id": ref})
				}
				r2AssertRefusalHTTP(t, w, api, auditDir, tc.fileName, tc.entryName,
					tc.ruleWords, tc.markers)
				if len(tc.requireText) > 0 {
					var resp struct {
						Error string `json:"error"`
					}
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), "body: %s", w.Body.String())
					for _, want := range tc.requireText {
						assert.Contains(t, resp.Error, want,
							"the refusal must state %q; got %q", want, resp.Error)
					}
				}
			})
		}
	}
}

// --- row 10: the review route writes exactly one refusal ---------------------

// TestInstallSkill1573_ReviewRefusalWritesExactlyOneAuditEntry (checker row
// 10): every core bad ZIP fixture (and the corrupt-entry and truncated-data
// extras) driven through POST /skills/install/review answers 400 and writes
// EXACTLY ONE matching refused skill.write entry — kind, slug, tool, reason —
// with no stage/review/installed residue; a valid review writes none. The
// round-1 tests drove direct installs only and counted with >=1, which the
// duplicate-audit mutant slipped through.
// Mutant: emitting the refusal audit twice fails every require.Len(..., 1)
// below.
func TestInstallSkill1573_ReviewRefusalWritesExactlyOneAuditEntry(t *testing.T) {
	for _, tc := range r2CoreBadZipFixtures(t) {
		t.Run(tc.name, func(t *testing.T) {
			api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
			auditDir := r2WireAudit(t, api)
			ref := uat2StoreUpload(t, api, tc.fileName, tc.data)
			w := uat2PostSkills(t, api, "/api/v1/skills/install/review", map[string]any{"upload_id": ref})
			r2AssertRefusalHTTP(t, w, api, auditDir, tc.fileName, tc.entryName,
				tc.ruleWords, tc.markers)
		})
	}

	t.Run("valid_review_control_writes_none", func(t *testing.T) {
		api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
		auditDir := r2WireAudit(t, api)
		data := uat2BuildZip(t, []uat2ZipEntry{
			{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-ok")},
			{name: "reference/a.md", mode: 0o644, body: "ref\n"},
		})
		ref := uat2StoreUpload(t, api, "1573r2-ok.zip", data)
		w := uat2PostSkills(t, api, "/api/v1/skills/install/review", map[string]any{"upload_id": ref})
		require.Equal(t, http.StatusOK, w.Code,
			"the control upload must open a review; body: %s", w.Body.String())
		refused := r2RefusedEntries(refusal1573ReadAudit(t, auditDir))
		assert.Empty(t, refused,
			"a valid review writes no refused audit entry; audit held: %v",
			refusal1573RawList(refused))
	})
}

// --- F1: strict ZIP-path checking refuses like the default -------------------

// TestInstallSkill1573_StrictZipPathTraversalIsTypedRefusal (checker finding
// F1, RED on this head): under GODEBUG=zipinsecurepath=0 the traversal archive
// must give the SAME typed refusal as under the default — 400, one refused
// audit line, the offending entry kept. Today the strict open error escapes
// StageUploadedSkill unclassified and the gateway answers 502 with no audit
// entry, losing the entry name.
func TestInstallSkill1573_StrictZipPathTraversalIsTypedRefusal(t *testing.T) {
	r2SetStrictZipPaths(t)
	data := uat2BuildZip(t, []uat2ZipEntry{
		{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573r2-strict")},
		{name: "../1573r2-escape.txt", mode: 0o644, body: refusal1573TraversalPayload},
	})
	api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
	auditDir := r2WireAudit(t, api)
	w := uat2InstallNamed(t, api, "1573r2-strict.zip", data, nil)
	r2AssertRefusalHTTP(t, w, api, auditDir, "1573r2-strict.zip", "../1573r2-escape.txt",
		[]string{"path", "unsafe", "escape", "traversal", "outside", "insecure"},
		[]string{refusal1573TraversalPayload})
}

// --- F3: JSON-shaped frontmatter version parity ------------------------------

// r2JSONVersionRows are the two accepted JSON-shaped frontmatter spellings the
// checker's F3 observation used. The capitalized key is RED on this head: the
// loader's JSON fast path reads it (case-insensitive) as 2.3.4 while the
// upload result's exact lowercase YAML key lookup loses it, so review/install
// show 0.0.0 beside a list that says 2.3.4.
func r2JSONVersionRows() []struct {
	name        string
	frontmatter string
} {
	return []struct {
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
	}
}

// TestUploadInstallReviewR2_JsonVersionMatchesList (checker finding F3, brief
// C): the upload result's version label and the skill list's label must be the
// SAME declared 2.3.4. RED on this head for the capitalized key: the install
// answer says 0.0.0 while the list says 2.3.4.
// Mutant: teaching the list's JSON fast path to drop the version (or keeping
// the upload result's exact-key-only lookup while the list reads the key)
// breaks the parity this test pins.
func TestUploadInstallReviewR2_JsonVersionMatchesList(t *testing.T) {
	for _, tc := range r2JSONVersionRows() {
		t.Run(tc.name, func(t *testing.T) {
			api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
			md := "---\n" + tc.frontmatter + "\n---\n\nBody.\n"
			data := uat2BuildZip(t, []uat2ZipEntry{{name: "SKILL.md", mode: 0o644, body: md}})
			w := r2ReviewThenInstallData(t, api, "1573r2-jsonver.zip", data)
			require.Equal(t, http.StatusOK, w.Code,
				"the accepted upload installs through the review chain; body: %s", w.Body.String())

			var installed generated.Skill
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &installed),
				"the install answer is the installed skill: %s", w.Body.String())
			assert.Equal(t, "2.3.4", installed.Version,
				"the upload result must carry the declared version label; got %q", installed.Version)

			w2 := httptest.NewRecorder()
			api.HandleSkills(w2, httptest.NewRequest(http.MethodGet, "/api/v1/skills", nil))
			require.Equal(t, http.StatusOK, w2.Code, "body: %s", w2.Body.String())
			var listed []generated.Skill
			require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &listed), "body: %s", w2.Body.String())
			found := false
			for _, s := range listed {
				if s.Id == "1573r2-jsonver" {
					found = true
					assert.Equal(t, installed.Version, s.Version,
						"the upload result and the skill list must read the same label (upload %q vs list %q)",
						installed.Version, s.Version)
				}
			}
			assert.True(t, found, "the installed skill must be listed")
		})
	}
}

// TestUploadInstallReviewR2_ReviewAndInstallMatchListLabel (checker finding F3,
// brief C): the review, the install answer and the skill list must all show
// the SAME declared label. RED on this head for the capitalized key: the
// review answers 0.0.0 while the list says 2.3.4.
// Mutant: changing installedSkillVersion to drop an accepted label (or the
// upload result to lose it, as today for the capitalized key) breaks the
// three-way parity this test pins.
func TestUploadInstallReviewR2_ReviewAndInstallMatchListLabel(t *testing.T) {
	for _, tc := range r2JSONVersionRows() {
		t.Run(tc.name, func(t *testing.T) {
			api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
			md := "---\n" + tc.frontmatter + "\n---\n\nBody.\n"
			data := uat2BuildZip(t, []uat2ZipEntry{{name: "SKILL.md", mode: 0o644, body: md}})
			ref := uat2StoreUpload(t, api, "1573r2-jsonver.zip", data)
			rv := uat2PostSkills(t, api, "/api/v1/skills/install/review", map[string]any{"upload_id": ref})
			require.Equal(t, http.StatusOK, rv.Code,
				"the accepted upload opens an install review; body: %s", rv.Body.String())
			var review struct {
				ReviewID string `json:"review_id"`
				Version  string `json:"version"`
			}
			require.NoError(t, json.Unmarshal(rv.Body.Bytes(), &review),
				"the review answer is the SkillInstallReview object: %s", rv.Body.String())
			assert.Equal(t, "2.3.4", review.Version,
				"the review must carry the declared version label; got %q", review.Version)

			body, err := json.Marshal(map[string]any{"upload_id": ref, "review_id": review.ReviewID})
			require.NoError(t, err)
			r := httptest.NewRequest(http.MethodPost, "/api/v1/skills/install", bytes.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			api.HandleSkills(w, r)
			require.Equal(t, http.StatusOK, w.Code,
				"the review publishes the install; body: %s", w.Body.String())
			var installed generated.Skill
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &installed),
				"the install answer is the installed skill: %s", w.Body.String())

			w2 := httptest.NewRecorder()
			api.HandleSkills(w2, httptest.NewRequest(http.MethodGet, "/api/v1/skills", nil))
			require.Equal(t, http.StatusOK, w2.Code, "body: %s", w2.Body.String())
			var listed []generated.Skill
			require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &listed), "body: %s", w2.Body.String())
			listVersion := ""
			found := false
			for _, s := range listed {
				if s.Id == "1573r2-jsonver" {
					found = true
					listVersion = s.Version
				}
			}
			require.True(t, found, "the installed skill must be listed")
			assert.Equal(t, "2.3.4", listVersion,
				"the skill list must carry the declared version label; got %q", listVersion)
			assert.Equal(t, listVersion, review.Version,
				"the review and the list must read the same label (review %q vs list %q)",
				review.Version, listVersion)
			assert.Equal(t, listVersion, installed.Version,
				"the install answer and the list must read the same label (install %q vs list %q)",
				installed.Version, listVersion)
		})
	}
}

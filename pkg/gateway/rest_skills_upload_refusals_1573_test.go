package gateway

// Issue #1573 (RED): each bad upload through POST /api/v1/skills/install must
// be answered with the contract's client-error refusal — 400BadRequest
// (contracts/openapi.yaml POST /skills/install; 502 is reserved for registry
// unavailability) — carrying a safe reason (the rule broken plus the offending
// entry name, never file content), and must write a refused skill.write audit
// entry, leaving nothing staged. Today every ZIP-staging fault falls out of
// StageUploadedSkill as a raw error and installSkill maps it to 502 "could not
// stage skill" with logsafeWarn only — no audit entry.
//
// Oracle: /workspace/logs/skills-1573/issue-1573.md ("each bad zip gives 4xx,
// reason, audit entry, nothing staged") and the /skills/install contract.
//
// Cases mirror pkg/skills/upload_refusals_1573_test.go: that file pins the
// staging classification (typed ErrUploadRefused); this file pins the
// installSkill HTTP contract, the audit entry and the on-disk residue. The
// refusal reason wording itself is not fixed by the contract and is asserted
// only at oracle level (entry name / rule vocabulary / no content).
//
// Direct installs are used: staging precedes the trust gate, so a staging
// refusal surfaces on POST /skills/install without a review (same shape the
// existing wrapped-folder test pins for the typed refusal family).

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	refusal1573TraversalPayload = "1573-traversal-content-secret"
	refusal1573OversizeMarker   = "1573-oversize-content-secret"
	refusal1573SymlinkTarget    = "/etc/1573-symlink-content-secret"
	refusal1573BrokenMagic      = "1573-malformed-content-secret"

	// refusal1573PerEntryLimit sizes the oversized-entry case: the per-entry
	// expanded-bytes ceiling of pkg/utils/zip.go (5 MiB, unexported, at this
	// commit). Input sizing only; the expected outcome comes from the oracle.
	refusal1573PerEntryLimit = 5 * 1024 * 1024
)

// refusal1573Case mirrors the staging-level table. data is the archive the
// media store holds for upload_id.
type refusal1573Case struct {
	name     string
	fileName string
	data     func(t *testing.T) []byte
	// entryName must appear in the refusal reason; empty when no single
	// entry applies (malformed zip, entry-count rule).
	entryName string
	ruleWords []string
	markers   []string
}

func refusal1573GatewayCases() []refusal1573Case {
	return []refusal1573Case{
		{
			name:     "path traversal entry",
			fileName: "1573-trav.zip",
			data: func(t *testing.T) []byte {
				return uat2BuildZip(t, []uat2ZipEntry{
					{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573-trav")},
					{name: "../1573-escape.txt", mode: 0o644, body: refusal1573TraversalPayload},
				})
			},
			entryName: "../1573-escape.txt",
			ruleWords: []string{"path", "unsafe", "escape", "traversal", "outside"},
			markers:   []string{refusal1573TraversalPayload},
		},
		{
			name:     "oversized entry",
			fileName: "1573-big.zip",
			data: func(t *testing.T) []byte {
				body := strings.Repeat("x", refusal1573PerEntryLimit+1-len(refusal1573OversizeMarker)) + refusal1573OversizeMarker
				return uat2BuildZip(t, []uat2ZipEntry{
					{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573-big")},
					{name: "1573-big.bin", mode: 0o644, body: body},
				})
			},
			entryName: "1573-big.bin",
			ruleWords: []string{"large", "size", "bytes", "exceed", "limit"},
			markers:   []string{refusal1573OversizeMarker},
		},
		{
			name:     "symlink entry",
			fileName: "1573-sym.zip",
			data: func(t *testing.T) []byte {
				return uat2BuildZip(t, []uat2ZipEntry{
					{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573-sym")},
					{name: "1573-sym", mode: fs.ModeSymlink | 0o777, body: refusal1573SymlinkTarget},
				})
			},
			entryName: "1573-sym",
			ruleWords: []string{"symlink", "symbolic", "link"},
			markers:   []string{refusal1573SymlinkTarget},
		},
		{
			name:     "malformed zip",
			fileName: "1573-broken.zip",
			data: func(t *testing.T) []byte {
				return []byte(refusal1573BrokenMagic + " — not a zip archive at all")
			},
			entryName: "",
			ruleWords: []string{"zip", "invalid", "archive", "read"},
			markers:   []string{refusal1573BrokenMagic},
		},
		{
			name:     "too many entries",
			fileName: "1573-many.zip",
			data: func(t *testing.T) []byte {
				entries := make([]uat2ZipEntry, 0, skills.MaxUploadedSkillArchiveEntries+1)
				entries = append(entries, uat2ZipEntry{name: "SKILL.md", mode: 0o644, body: gatewaySkillMDFor1573("1573-many")})
				for i := 1; i <= skills.MaxUploadedSkillArchiveEntries; i++ {
					entries = append(entries, uat2ZipEntry{name: fmt.Sprintf("assets/%04d.txt", i), mode: 0o644, body: "x"})
				}
				return uat2BuildZip(t, entries)
			},
			entryName: "",
			ruleWords: []string{"entries", "entry", "many", "limit", "files"},
		},
	}
}

// gatewaySkillMDFor1573 is a valid SKILL.md whose frontmatter name matches the
// upload's file-name slug, so the only defect in each case is the one under
// test.
func gatewaySkillMDFor1573(slug string) string {
	return "---\nname: " + slug + "\ndescription: Issue 1573 refusal test skill.\n---\n\nBody.\n"
}

// refusal1573MentionsAny reports whether s carries any of the words
// (case-insensitive), the wording-tolerant form of "the reason names the rule".
func refusal1573MentionsAny(s string, words []string) bool {
	lower := strings.ToLower(s)
	for _, w := range words {
		if strings.Contains(lower, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

func TestInstallSkill1573_BadUploadsAnswer400WithSafeReason(t *testing.T) {
	for _, tc := range refusal1573GatewayCases() {
		t.Run(tc.name, func(t *testing.T) {
			api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
			w := uat2InstallNamed(t, api, tc.fileName, tc.data(t), nil)

			// The contract's only client-error class for invalid request
			// content is 400BadRequest; 502 means an unavailable registry.
			assert.Equal(t, http.StatusBadRequest, w.Code,
				"a bad upload is the caller's mistake and must be refused 4xx, not 502; body: %s", w.Body.String())
			assert.NotContains(t, w.Body.String(), "could not stage skill",
				"the generic staging-failure text must not surface for a bad upload")
			assert.NotContains(t, w.Body.String(), "server storage or configuration failed",
				"a bad upload is not a server fault")

			var resp struct {
				Error string `json:"error"`
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), "body: %s", w.Body.String())
			require.NotEmpty(t, resp.Error, "the refusal must carry a reason; body: %s", w.Body.String())
			if tc.entryName != "" {
				assert.Contains(t, resp.Error, tc.entryName,
					"the refusal reason must name the offending entry (issue #1573)")
			}
			assert.True(t, refusal1573MentionsAny(resp.Error, tc.ruleWords),
				"the refusal reason must name the broken rule (any of %v); got %q", tc.ruleWords, resp.Error)
			for _, marker := range tc.markers {
				assert.NotContains(t, resp.Error, marker,
					"the refusal reason must never carry file content (issue #1573)")
			}

			// Nothing staged, nothing installed (the slug is the upload
			// file's base name).
			slug := strings.TrimSuffix(tc.fileName, ".zip")
			staged, readErr := os.ReadDir(filepath.Join(api.homePath, "skills", ".staging"))
			if readErr != nil {
				assert.ErrorIs(t, readErr, os.ErrNotExist)
			} else {
				assert.Empty(t, staged, "staging is left empty after a refusal")
			}
			_, statErr := os.Stat(filepath.Join(api.homePath, "skills", slug))
			assert.ErrorIs(t, statErr, os.ErrNotExist, "nothing was installed")
		})
	}
}

// capturedAuditEntry1573 is one parsed audit line with its raw text kept for
// substring assertions.
type capturedAuditEntry1573 struct {
	audit.Entry
	raw string
}

// refusal1573ReadAuditRaw reads every audit file in dir into one string.
func refusal1573ReadAuditRaw(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var sb strings.Builder
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		b, readErr := os.ReadFile(filepath.Join(dir, e.Name()))
		require.NoError(t, readErr)
		sb.Write(b)
	}
	return sb.String()
}

// refusal1573ReadAudit parses the audit lines (one JSON object per line,
// pkg/audit Logger.Log) into entries.
func refusal1573ReadAudit(t *testing.T, dir string) []capturedAuditEntry1573 {
	t.Helper()
	var out []capturedAuditEntry1573
	for _, line := range strings.Split(refusal1573ReadAuditRaw(t, dir), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var e audit.Entry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("audit line is not an audit.Entry JSON object: %v; line: %s", err, line)
		}
		out = append(out, capturedAuditEntry1573{Entry: e, raw: line})
	}
	return out
}

func refusal1573RawList(entries []capturedAuditEntry1573) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.raw)
	}
	return out
}

// TestInstallSkill1573_BadUploadsWriteRefusedAuditEntry pins the refused audit
// entry (issue #1573: "a refused audit entry is written for each"; today only a
// logsafeWarn is written and the audit has no refused entry). The capture wires
// BOTH production seams of the skills audit trail to one real logger in a temp
// dir — skills.SetAuditLogger (production-wired in pkg/tools/resolvepath.go)
// and restAPI.auditor — so the test observes the refusal whichever seam the fix
// emits through. Cleanup restores the skills global to nil: no test in this
// package sets it (package test binaries are per-package, so pkg/skills' own
// usage cannot leak here), so nil preserves the status quo.
func TestInstallSkill1573_BadUploadsWriteRefusedAuditEntry(t *testing.T) {
	for _, tc := range refusal1573GatewayCases() {
		t.Run(tc.name, func(t *testing.T) {
			auditDir := t.TempDir()
			logger, err := audit.NewLogger(audit.LoggerConfig{Dir: auditDir, RetentionDays: 1})
			require.NoError(t, err)
			t.Cleanup(func() { _ = logger.Close() })
			skills.SetAuditLogger(logger)
			t.Cleanup(func() { skills.SetAuditLogger(nil) })

			api := newTestRestAPIWithSkillsDirs(t, t.TempDir())
			api.auditor = logger

			w := uat2InstallNamed(t, api, tc.fileName, tc.data(t), nil)
			// assert (not require): the audit facet must show its own
			// expected-vs-actual even while the status is still wrong.
			assert.Equal(t, http.StatusBadRequest, w.Code,
				"the refusal itself must answer 4xx; body: %s", w.Body.String())

			entries := refusal1573ReadAudit(t, auditDir)
			refused := 0
			for _, e := range entries {
				if e.Event == "skill.write" && e.Decision == audit.DecisionSkillRefused {
					refused++
				}
			}
			assert.GreaterOrEqual(t, refused, 1,
				"a refused audit entry must be written for a refused upload; audit held %d entries: %v",
				len(entries), refusal1573RawList(entries))

			raw := refusal1573ReadAuditRaw(t, auditDir)
			if tc.entryName != "" {
				assert.Contains(t, raw, tc.entryName,
					"the refused audit entry must name the offending entry (issue #1573)")
			}
			for _, marker := range tc.markers {
				assert.NotContains(t, raw, marker,
					"the audit entry must never carry file content (issue #1573)")
			}
		})
	}
}

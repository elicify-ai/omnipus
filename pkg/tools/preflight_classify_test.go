// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// D7 pre-flight write-classifier coverage (ADR-092): the classifier in
// preflight.go must recognize every common write-capable command, not just
// cp/rm/tee/`>`, or a command like `touch /etc/x` is silently misclassified
// as a read (open under ADR-063 D2 for a non-ReadConfined agent) and Auto
// mode never escalates for it — the kernel sandbox remains the real
// boundary, but the prompt itself should fire.
//
// These tests exercise the classifier end-to-end via
// enforceShellPermissionMode (the same entry point
// shell_permission_mode_test.go's DoD tests use, and permTestFixture
// defined there), not ClassifyPathOperations in isolation. The table checks
// which commands get a per-call path grant and which are refused before any
// approval or access is granted.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnforceShellPermissionMode_D7ClassifiesCommonWriteCommands(t *testing.T) {
	const (
		refusedSed        = "sed WITHOUT -i outside workspace is read-only, never escalates"
		refusedScpOutside = "scp remote source, local dest outside escalates"
		refusedScpInside  = "scp remote source, local dest inside"
	)
	cases := []struct {
		name         string
		cmd          func(workDir, outsideDir string) string
		wantEscalate bool
	}{
		{"touch outside workspace", func(w, o string) string {
			return "touch " + filepath.Join(o, "new.txt")
		}, true},
		{"touch inside workspace", func(w, o string) string {
			return "touch " + filepath.Join(w, "new.txt")
		}, false},

		{"mkdir outside workspace", func(w, o string) string {
			return "mkdir " + filepath.Join(o, "newdir")
		}, true},
		{"mkdir inside workspace", func(w, o string) string {
			return "mkdir " + filepath.Join(w, "newdir")
		}, false},

		{"ln outside workspace (linkname escalates)", func(w, o string) string {
			return "ln " + filepath.Join(w, "src") + " " + filepath.Join(o, "link")
		}, true},
		{"ln inside workspace", func(w, o string) string {
			return "ln " + filepath.Join(w, "src") + " " + filepath.Join(w, "link")
		}, false},

		{"chmod outside workspace", func(w, o string) string {
			return "chmod 755 " + filepath.Join(o, "f")
		}, true},
		{"chmod inside workspace", func(w, o string) string {
			return "chmod 755 " + filepath.Join(w, "f")
		}, false},

		{"chown outside workspace", func(w, o string) string {
			return "chown alice " + filepath.Join(o, "f")
		}, true},
		{"chown inside workspace", func(w, o string) string {
			return "chown alice " + filepath.Join(w, "f")
		}, false},

		{"truncate outside workspace", func(w, o string) string {
			return "truncate -s 0 " + filepath.Join(o, "f")
		}, true},
		{"truncate inside workspace", func(w, o string) string {
			return "truncate -s 0 " + filepath.Join(w, "f")
		}, false},

		{"install outside workspace (dest escalates)", func(w, o string) string {
			return "install " + filepath.Join(w, "src") + " " + filepath.Join(o, "dst")
		}, true},
		{"install inside workspace", func(w, o string) string {
			return "install " + filepath.Join(w, "src") + " " + filepath.Join(w, "dst")
		}, false},

		{"dd of= outside workspace", func(w, o string) string {
			return "dd if=/dev/zero of=" + filepath.Join(o, "f") + " bs=1 count=1"
		}, true},
		{"dd of= inside workspace", func(w, o string) string {
			return "dd if=/dev/zero of=" + filepath.Join(w, "f") + " bs=1 count=1"
		}, false},

		{"sed -i outside workspace", func(w, o string) string {
			return "sed -i s/a/b/ " + filepath.Join(o, "f")
		}, true},
		{"sed -i inside workspace", func(w, o string) string {
			return "sed -i s/a/b/ " + filepath.Join(w, "f")
		}, false},
		{refusedSed, func(w, o string) string {
			return "sed s/a/b/ " + filepath.Join(o, "f")
		}, false},

		{"rsync two local paths, dest outside escalates", func(w, o string) string {
			return "rsync -av " + filepath.Join(w, "src") + " " + filepath.Join(o, "dst")
		}, true},
		{"rsync two local paths, both inside", func(w, o string) string {
			return "rsync -av " + filepath.Join(w, "src") + " " + filepath.Join(w, "dst")
		}, false},
		{refusedScpOutside, func(w, o string) string {
			return "scp user@host:/remote/file " + filepath.Join(o, "dst")
		}, false},
		{refusedScpInside, func(w, o string) string {
			return "scp user@host:/remote/file " + filepath.Join(w, "dst")
		}, false},

		// A relative remote path leaves the local destination as the only full
		// path in the command, so the verdict is about that destination.
		{"scp download, dest outside escalates", func(w, o string) string {
			return "scp user@host:file " + filepath.Join(o, "dst")
		}, true},
		{"scp download, dest inside", func(w, o string) string {
			return "scp user@host:file " + filepath.Join(w, "dst")
		}, false},
		{"rsync download, dest outside escalates", func(w, o string) string {
			return "rsync -av user@host:file " + filepath.Join(o, "dst")
		}, true},
		{"rsync download, dest inside", func(w, o string) string {
			return "rsync -av user@host:file " + filepath.Join(w, "dst")
		}, false},

		{"append redirect outside workspace", func(w, o string) string {
			return "echo hi >> " + filepath.Join(o, "f")
		}, true},
		{"append redirect inside workspace", func(w, o string) string {
			return "echo hi >> " + filepath.Join(w, "f")
		}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The approval counter covers both path and network questions.
			// For commands that may run, perm.pathGrants isolates D7's verdict.
			tool, ctx, requester, workDir := permTestFixture(t, ShellModeAuto, true)
			outsideDir, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)
			newOutside := tc.wantEscalate && (strings.HasPrefix(tc.name, "mkdir ") || strings.HasPrefix(tc.name, "ln "))
			// The refused scp row still exercises an existing outside destination.
			if (tc.wantEscalate && !newOutside) || tc.name == refusedScpOutside {
				for _, name := range []string{"new.txt", "f", "dst"} {
					require.NoError(t, os.WriteFile(filepath.Join(outsideDir, name), nil, 0o600))
				}
			}
			cmd := tc.cmd(workDir, outsideDir)
			perm, result := tool.enforceShellPermissionMode(ctx, cmd)
			// These named legacy rows keep the released tool's refusal, not
			// the old preflight-only allowance. FR-010 puts it before any card.
			var refusedPath, head string
			switch tc.name {
			case refusedSed:
				refusedPath, head = filepath.Join(outsideDir, "f"), "sed"
			case refusedScpOutside, refusedScpInside:
				refusedPath, head = "/remote/file", "scp"
			}
			if refusedPath != "" {
				require.Zero(t, requester.callCount(), "#2305 FR-010: no approval before a refusal")
				require.Nil(t, perm, "refused command must not get per-call path or network access")
				require.Empty(t, tool.approvalGrants.AllPathGrants(), "refused command must not leave a stored path grant")
				require.NotNil(t, result, "refusal must return an error result")
				require.True(t, result.IsError, "outside-path refusal must be an error")
				require.Nil(t, result.ExitCode, "refusal must precede child execution")
				require.Equal(t, d7OutsidePathRefusalText(refusedPath, workDir, head), result.ForLLM)
				return
			}
			if tc.wantEscalate {
				require.Zero(t, requester.callCount(), "a write outside must be refused before any card")
				require.Nil(t, perm, "a write outside must not get per-call path access: %q", cmd)
				require.NotNil(t, result, "an outside write must return a refusal: %q", cmd)
				require.True(t, result.IsError, "an outside write must be an error: %q", cmd)
				require.Nil(t, result.ExitCode, "refusal must precede child execution: %q", cmd)
				require.Equal(t, outsideWriteRefusal2305, result.ForLLM)
				require.Empty(t, tool.approvalGrants.AllPathGrants(), "a refused write must not leave a stored path grant")
				outside := map[string]string{
					"touch outside workspace":                       "new.txt",
					"mkdir outside workspace":                       "newdir",
					"ln outside workspace (linkname escalates)":     "link",
					"chmod outside workspace":                       "f",
					"chown outside workspace":                       "f",
					"truncate outside workspace":                    "f",
					"install outside workspace (dest escalates)":    "dst",
					"dd of= outside workspace":                      "f",
					"sed -i outside workspace":                      "f",
					"rsync two local paths, dest outside escalates": "dst",
					"append redirect outside workspace":             "f",
					"scp download, dest outside escalates":          "dst",
					"rsync download, dest outside escalates":        "dst",
				}[tc.name]
				require.NotEmpty(t, outside, "case %q must name its outside target", tc.name)
				if newOutside {
					_, statErr := os.Lstat(filepath.Join(outsideDir, outside))
					assert.ErrorIs(t, statErr, os.ErrNotExist, "the refused command must not create %s", outside)
				} else {
					data, readErr := os.ReadFile(filepath.Join(outsideDir, outside))
					require.NoError(t, readErr)
					assert.Empty(t, data, "the refused command must leave %s unchanged", outside)
				}
				return
			}
			require.Zero(t, requester.callCount(), "#2305: writes inside the workspace leave no card")
			require.Nil(t, result, "an inside-workspace command must not be refused: %q", cmd)
			require.NotNil(t, perm)
			assert.Empty(t, perm.pathGrants, "an inside-workspace command needs no per-call grant: %q", cmd)
		})
	}
}

// FR-010 retains the released outside-path refusal for these three rows.
// Keep the expected wording independent of the guard's formatter and allowlist.
func d7OutsidePathRefusalText(path, workDir, head string) string {
	return fmt.Sprintf("Command blocked by safety guard (path outside working dir): %q is outside the effective working directory %q and no mount covers it. "+
		"The guard treats this reference as a WRITE because %q is not on the guard's read-only allowlist "+
		"(basename, cat, cksum, cmp, diff, dirname, du, egrep, fgrep, grep, head, ls, md5sum, nl, readlink, realpath, rg, sha1sum, sha256sum, sha512sum, shasum, stat, strings, tail, wc) — "+
		"it has a flag or mode that can write to a path named on its command line, so the guard cannot prove this use is a read. "+
		"Reads outside the working directory are allowed (ADR-068) only when the guard can PROVE the reference is a read from the command text; every other reference needs a folder connected to the workspace. "+
		"read_file and list_directory answer the same read without this limitation. "+
		"Rule: bash workspace path guard (RestrictToWorkspace): writes, and references the guard cannot prove are reads, stay inside the working directory and connected folders. "+
		"To work in that folder, request a mount for it (request_mount).", path, workDir, head)
}

// Read-only commands must never escalate under Auto, even against a path
// outside the workspace — SEC's "open reads" posture (ADR-063 D2) for a
// non-ReadConfined agent. A regression here would mean the write-command
// classifier additions above became overbroad and started flagging reads.
func TestEnforceShellPermissionMode_D7ReadOnlyCommandsNeverEscalate(t *testing.T) {
	cases := []struct {
		name string
		cmd  func(outsideDir string) string
	}{
		{"cat outside workspace", func(o string) string { return "cat " + filepath.Join(o, "f") }},
		{"ls outside workspace", func(o string) string { return "ls " + filepath.Join(o) }},
		{"grep outside workspace", func(o string) string { return "grep foo " + filepath.Join(o, "f") }},
		{"head outside workspace", func(o string) string { return "head " + filepath.Join(o, "f") }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool, ctx, requester, _ := permTestFixture(t, ShellModeAuto, true)
			outsideDir, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)

			cmd := tc.cmd(outsideDir)
			_, result := tool.enforceShellPermissionMode(ctx, cmd)
			require.Nil(t, result, "a read-only command must never be refused: %q", cmd)
			assert.Equal(t, 0, requester.callCount(), "read-only command %q must never escalate", cmd)
		})
	}
}

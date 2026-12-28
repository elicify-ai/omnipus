//go:build s1seams && (linux || darwin)

package agent

import (
	"image/color"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestOwnLibraryAttachmentAnnouncesAPathOnlyWhenTheTurnCanOpenIt(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode fs.FileMode
	}{
		{"readable", 0o600},
		{"permission denied", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.mode == 0 && os.Geteuid() == 0 {
				t.Skip("the root process can open regular files without read permission; run this case as a non-root user")
			}
			const name = "example-picture.png"
			f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
				cfg.Agents.Defaults.RestrictToWorkspace = true
				cfg.Agents.Defaults.AllowReadOutsideWorkspace = false
			}, loopImageTerminal())
			path := filepath.Join(f.workDir, name)
			picture := imagefixture.Picture(t, color.NRGBA{B: 132, A: 255})
			require.NoError(t, os.WriteFile(path, picture, 0o600))
			legacyRef := loopImageAttachmentRef(t, f, path, name, "image/png")
			require.NoError(t, os.Chmod(path, tc.mode))
			info, err := os.Stat(path)
			require.NoError(t, err, "the process can see file metadata")
			require.True(t, info.Mode().IsRegular())
			if tc.mode == 0 {
				_, err := os.ReadFile(path)
				require.ErrorIs(t, err, fs.ErrPermission, "the process cannot open this file despite seeing metadata")
			} else {
				got, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, picture, got)
			}

			loopImageAttachmentTurn(t, f, legacyRef)
			traffic := f.provider.Requests()
			require.Len(t, traffic, 1, "scripted model receives exactly one turn with the attachment")
			var lines []string
			for _, m := range traffic[0] {
				if m.Role != "user" {
					continue
				}
				for line := range strings.SplitSeq(m.Content, "\n") {
					if strings.HasPrefix(line, "[user uploaded:") || strings.HasPrefix(line, "[attached file can't be used:") || strings.HasPrefix(line, "[attachment unavailable:") {
						lines = append(lines, line)
					}
				}
				assert.NotContains(t, m.Content, path, "the host path is not a turn-visible path")
			}
			if tc.mode == 0 {
				assert.Equal(t, []string{"[attached file can't be used: " + name + ". Ask the user to attach it again.]"}, lines)
			} else {
				assert.Equal(t, []string{"[user uploaded: " + name + "]"}, lines)
			}
		})
	}
}

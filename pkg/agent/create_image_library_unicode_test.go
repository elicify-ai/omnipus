//go:build s1seams

package agent

import (
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

// FR-32, S-12 and #2310 row 3: check the attachment announcement, not
// later handling of legacy media references.
func TestA2LibraryAnnouncementRejectsUnsafeUnicodeButKeepsOrdinaryUnicode(t *testing.T) {
	f := newLoopImageFixture(t)
	own := testHarnessWorkspaceMembershipID
	picture := imagefixture.Picture(t, color.NRGBA{G: 165, A: 255})
	announce := func(t *testing.T, name string) scopedImageAnnouncement {
		t.Helper()
		path := filepath.Join(f.workDir, name)
		require.NoError(t, os.WriteFile(path, picture, 0o600))
		ref := loopImageAttachmentRef(t, f, path, name, "image/png")
		got := scopedImageAttachmentAnnouncement(t, f, own, ref, true)
		require.Equal(t, []string{path}, got.checks, "the real Library attachment reached this turn's read check")
		return got
	}
	for _, ordinary := range []string{
		"café-中文-🙂.png",
		"family-👩\u200d👩\u200d👧\u200d👦.png",
		"می\u200cروم.png",
		"क्\u200dष.png",
	} {
		witness := announce(t, ordinary)
		require.Equal(t, "\n\n[user uploaded: "+ordinary+"]", witness.text)
	}
	for _, tc := range []struct{ name, filename string }{
		{"line-separator", "row\u2028one.png"},
		{"paragraph-separator", "para\u2029one.png"},
		{"direction-override", "direction\u202eone.png"},
		{"direction-isolate", "isolate\u2066one.png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := announce(t, tc.filename)
			require.False(t, strings.Contains(got.text, "[user uploaded:"), "do not announce a path with this formatting character")
			require.True(t, strings.HasPrefix(strings.TrimSpace(got.text), "[attached file can't be used: "))
			require.True(t, strings.HasSuffix(got.text, ". Ask the user to attach it again.]"))
		})
	}
}

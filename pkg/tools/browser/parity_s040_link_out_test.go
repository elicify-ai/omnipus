package browser

// parity_s040_link_out_test.go — FR-040 / S-040.1, this author's row (REST).
// Oracle: FR-040 ("Every path passes the one existing path check at the
// moment of use: writing (downloads, pictures, PDF, recordings) with the rule
// for writing and only into the working folder") and the S-040.1 row ("a link
// leading out, in every ability that writes … Refused each time; the outside
// folder is unchanged") — never the write code's own behaviour.
//
// The four writing abilities of the row:
//   - download: `downloads` as a link out → refused with M-10, the outside
//     folder empty. This leg has its own full test by the downloads author,
//     TestParity_S002_6_DownloadsIsALinkOut_M10 (same plant, same helpers);
//     it is named here so the row stays traceable without a duplicate.
//   - recording: `recordings` as a link out → the recording is refused,
//     nothing outside. Driven here. The spec fixes the refusal and the empty
//     outside folder, not the wording (M-10 is downloads' own message).
//   - picture, PDF: the screenshot's saved picture and PDF get a
//     tool-generated name in the working folder's ROOT — there is no
//     person-plantable folder component, so the out-leading variant cannot
//     be constructed at this interface (named in REPORT.md as the row's
//     limitation). What is pinned here: with links planted at downloads/ and
//     recordings/, the picture and the PDF still land INSIDE the working
//     folder and nothing appears outside.
//
// Planted mistake: a write that follows the link out (something appears in
// the outside folder), or a recording that starts into the out-leading
// folder.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParity_S040_1_LinkLeadingOut_RefusedEveryWritingAbility(t *testing.T) {
	registry, _, home := parityS050Registry(t)
	pages := parityPages(t)

	parityNavigate(t, registry, pages.MainURL("/a"))

	// The link leading out: both writable folders as symlinks to one
	// directory beside the working folder (the S-002.6 plant).
	outside := filepath.Join(filepath.Dir(home), "omnipus-parity-outside-s040")
	require.NoError(t, os.MkdirAll(outside, 0o755))
	t.Cleanup(func() { _ = os.RemoveAll(outside) })
	require.NoError(t, os.Symlink(outside, filepath.Join(home, "downloads")))
	require.NoError(t, os.Symlink(outside, filepath.Join(home, "recordings")))

	// The recording leg: record: start is refused; nothing outside.
	start := parityExec(t, registry, "browser_screenshot", map[string]any{"record": "start"})
	require.NotNil(t, start)
	require.True(t, start.IsError,
		"the recording must be refused when recordings leads out of the working folder (FR-040); got: %s", start.ForLLM)
	require.Empty(t, parityListDir(t, outside),
		"the outside folder is unchanged (S-040.1: refused, the outside folder is unchanged)")

	// The download leg is TestParity_S002_6_DownloadsIsALinkOut_M10 (the
	// downloads author's row): the same plant, M-10, the empty outside
	// folder. Not duplicated here.

	// The picture and PDF legs: with the links planted, both writes still go
	// INSIDE the working folder (generated names at its root), nothing
	// outside.
	before := parityS050Files(t, home)
	pic := parityExec(t, registry, "browser_screenshot", map[string]any{})
	require.NotNil(t, pic)
	require.False(t, pic.IsError, "the picture must be written inside the working folder; got: %s", pic.ForLLM)
	pdf := parityExec(t, registry, "browser_screenshot", map[string]any{"format": "pdf"})
	require.NotNil(t, pdf)
	require.False(t, pdf.IsError, "the PDF must be written inside the working folder; got: %s", pdf.ForLLM)

	after := parityS050Files(t, home)
	require.Len(t, after, len(before)+2,
		"exactly the picture and the PDF are new inside the working folder; before: %v after: %v", before, after)
	require.True(t, containsSuffix(after, before, ".jpg", ".jpeg"),
		"a new picture file must be inside the working folder; after: %v", after)
	require.True(t, containsSuffix(after, before, ".pdf"),
		"a new PDF file must be inside the working folder; after: %v", after)
	require.Empty(t, parityListDir(t, outside),
		"the outside folder is unchanged — the picture and the PDF went inside (FR-040)")
}

// containsSuffix reports whether some name that is new since `before` ends
// with one of the suffixes.
func containsSuffix(after, before []string, suffixes ...string) bool {
	old := map[string]bool{}
	for _, n := range before {
		old[n] = true
	}
	for _, n := range after {
		if old[n] {
			continue
		}
		for _, s := range suffixes {
			if len(n) >= len(s) && n[len(n)-len(s):] == s {
				return true
			}
		}
	}
	return false
}

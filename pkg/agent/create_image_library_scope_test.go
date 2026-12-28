//go:build s1seams

package agent

import (
	"bytes"
	"context"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/media"
	medialibrary "github.com/elicify-ai/omnipus/pkg/media/library"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

const scopeAttachmentPrompt = "Look at the attachment if the turn may open it."

type scopedImageAnnouncement struct {
	text   string
	checks []string
}

// Observe only the initial attachment announcement and read checks. The old
// plain-ref carrier may be presented after the announcement, without a change
// to the actual connector/media treatment in S-12.
func scopedImageAttachmentAnnouncement(t *testing.T, f *loopImageFixture, caller, ref string, restricted bool) scopedImageAnnouncement {
	t.Helper()
	ctx := tools.WithTurnWorkspaceDir(context.Background(), f.workDir)
	if caller != "" {
		ctx = tools.WithWorkspaceID(ctx, caller)
	}
	var checked []string
	readable := func(hostPath string) (string, bool) {
		checked = append(checked, hostPath)
		return tools.TurnReadablePath(ctx, f.tool.Home, restricted, nil, hostPath)
	}
	input := []providers.Message{{Role: "user", Content: scopeAttachmentPrompt, Media: []string{ref}}}
	got := resolveMediaRefsForTurn(input, f.media, 1<<20, "", "scripted-model", nil, nil, nil, caller, nil, readable)
	require.Len(t, got, 1)
	suffix, ok := strings.CutPrefix(got[0].Content, scopeAttachmentPrompt)
	require.True(t, ok, "the person's own words stay intact")
	end := strings.IndexByte(suffix, ']')
	require.GreaterOrEqual(t, end, 0, "an actual attachment announcement is required: %q", suffix)
	return scopedImageAnnouncement{text: suffix[:end+1], checks: checked}
}

func TestA2CreateImageOtherLibraryAnnouncementDoesNotDiscloseWhetherAFileExists(t *testing.T) {
	const own, other = testHarnessWorkspaceMembershipID, "scope-other-library"
	const recorded = "person-supplied.png"
	f := newLoopImageFixture(t)
	provisionTestWorkspace(t, other)
	otherDir := workspace.WorkDir(config.OmnipusHomeDir(), other)
	require.NoError(t, os.MkdirAll(otherDir, 0o700))
	path := filepath.Join(otherDir, "other-disk-name.png")
	payload := imagefixture.Picture(t, color.NRGBA{B: 185, A: 255})
	require.NoError(t, os.WriteFile(path, payload, 0o600))
	ref := loopImageAttachmentRef(t, f, path, recorded, "image/png")

	t.Run("8-foreign-plain-ref-stays-unavailable-without-read-restriction", func(t *testing.T) {
		got := scopedImageAttachmentAnnouncement(t, f, own, ref, false)
		require.Equal(t, "[attachment unavailable: person-supplied.png]", got.text,
			"S-12: the foreign Library announcement does not depend on the turn's read restriction")
		assertScopedUnavailableAnnouncement(t, got.text, recorded, otherDir)
		require.Equal(t, []string{path}, got.checks)
	})
	t.Run("9-no-workspace-and-no-announced-path", func(t *testing.T) {
		got := scopedImageAttachmentAnnouncement(t, f, "", ref, true)
		require.Equal(t, scopedImageAnnouncement{text: "[attachment unavailable: person-supplied.png]", checks: []string{path}}, got)
	})
	var exists scopedImageAnnouncement
	t.Run("1-present-plain-ref-announcement", func(t *testing.T) {
		require.FileExists(t, path)
		exists = scopedImageAttachmentAnnouncement(t, f, own, ref, true)
		assertScopedUnavailableAnnouncement(t, exists.text, recorded, otherDir)
		require.Equal(t, []string{path}, exists.checks)
	})
	t.Run("2-missing-plain-ref-has-the-same-announcement", func(t *testing.T) {
		require.NoError(t, os.Rename(path, path+".preserved"))
		require.NoFileExists(t, path)
		got := scopedImageAttachmentAnnouncement(t, f, own, ref, true)
		assertScopedUnavailableAnnouncement(t, got.text, recorded, otherDir)
		require.Equal(t, exists.text, got.text, "compare only the announcement, not downstream image/document presentation")
		require.Empty(t, got.checks, "missing file is handled before checking how to announce a path")
	})
}

func TestA2CreateImageOtherWorkspaceRefAnnouncementIsIndependentOfEntryLookup(t *testing.T) {
	const own = testHarnessWorkspaceMembershipID
	other := "scope-foreign-library"
	f := newLoopImageFixture(t)
	home := config.OmnipusHomeDir()
	provisionTestWorkspace(t, other)
	present, err := medialibrary.New(home, other)
	require.NoError(t, err)
	empty, err := medialibrary.New(t.TempDir(), other)
	require.NoError(t, err)
	payload := imagefixture.Picture(t, color.NRGBA{R: 176, A: 255})
	ref, _, err := present.UploadFixture("present-in-other-library.png", bytes.NewReader(payload))
	require.NoError(t, err)
	presentOnDisk, _, err := present.ResolvePathWithCaller(ref, &other)
	require.NoError(t, err)
	require.FileExists(t, presentOnDisk, "a real entry exists for this exact reference in the first case")
	_, _, err = empty.ResolvePathWithCaller(ref, &other)
	require.ErrorIs(t, err, medialibrary.ErrNotFound, "the same ref is absent from an independent empty Library in the second case")
	var seen []scopedImageAnnouncement
	for _, row := range []struct {
		name string
		lib  *medialibrary.Library
	}{
		{"3-ref-with-entry", present}, {"4-same-ref-without-entry", empty},
	} {
		t.Run(row.name, func(t *testing.T) {
			lookups := make([]string, 0, 1)
			f.media.SetWorkspaceLibraryProvider(func(id string) (media.WorkspaceLibraryResolver, error) {
				lookups = append(lookups, id)
				return row.lib, nil
			})
			path, _, directErr := f.media.ResolveWithMetaOpts(ref, media.WithCallerWorkspace(other))
			if row.lib == present {
				require.NoError(t, directErr)
				require.Equal(t, presentOnDisk, path)
			} else {
				require.ErrorIs(t, directErr, medialibrary.ErrNotFound)
			}
			require.Equal(t, []string{other}, lookups, "positive control: an authorized resolving caller reaches the backing Library")
			got := scopedImageAttachmentAnnouncement(t, f, own, ref, true)
			assertScopedUnavailableAnnouncement(t, got.text, ref, filepath.Dir(presentOnDisk))
			require.Empty(t, got.checks)
			require.Equal(t, []string{other}, lookups, "the workspace check is before any additional Library lookup")
			seen = append(seen, got)
		})
	}
	require.Len(t, seen, 2)
	require.Equal(t, seen[0].text, seen[1].text, "a refused workspace ref has exactly the same announcement in both states")
}

func TestA2CreateImageOwnLibraryMissingAndUnreadableAnnouncementsAskToReattach(t *testing.T) {
	own := testHarnessWorkspaceMembershipID
	f := newLoopImageFixture(t)
	png := imagefixture.Picture(t, color.NRGBA{G: 165, A: 255})
	plainPath := filepath.Join(f.workDir, "own.png")
	require.NoError(t, os.WriteFile(plainPath, png, 0o600))
	plain := loopImageAttachmentRef(t, f, plainPath, "own.png", "image/png")
	require.Equal(t, scopedImageAnnouncement{text: "\n\n[user uploaded: own.png]", checks: []string{plainPath}},
		scopedImageAttachmentAnnouncement(t, f, own, plain, true), "positive control: a real file and path check in this same workspace")
	library, err := medialibrary.New(config.OmnipusHomeDir(), own)
	require.NoError(t, err)
	f.media.SetWorkspaceLibraryProvider(func(id string) (media.WorkspaceLibraryResolver, error) {
		if id != own {
			return nil, fmt.Errorf("unexpected fixture workspace %q", id)
		}
		return library, nil
	})
	requireAgain := func(t *testing.T, got scopedImageAnnouncement, name, prefix string, checks []string) {
		t.Helper()
		require.Equal(t, scopedImageAnnouncement{text: prefix + "[attached file can't be used: " + name + ". Ask the user to attach it again.]", checks: checks}, got)
	}
	t.Run("5-missing-file-plain-ref", func(t *testing.T) {
		require.NoError(t, os.Rename(plainPath, plainPath+".preserved"))
		requireAgain(t, scopedImageAttachmentAnnouncement(t, f, own, plain, true), "own.png", "", nil)
	})
	t.Run("5-missing-file-own-workspace-ref", func(t *testing.T) {
		ref, _, err := library.UploadFixture("missing-library-disk-file.png", bytes.NewReader(png))
		require.NoError(t, err)
		path, _, err := f.media.ResolveWithMetaOpts(ref, media.WithCallerWorkspace(own))
		require.NoError(t, err)
		require.FileExists(t, path)
		require.NoError(t, os.Rename(path, path+".preserved"))
		requireAgain(t, scopedImageAttachmentAnnouncement(t, f, own, ref, true), "missing-library-disk-file.png", "", nil)
	})
	t.Run("6-missing-own-library-entry", func(t *testing.T) {
		ref := "media://workspace/" + own + "/00000000-0000-4000-8000-000000000033"
		_, _, err := f.media.ResolveWithMetaOpts(ref, media.WithCallerWorkspace(own))
		require.ErrorIs(t, err, medialibrary.ErrNotFound)
		requireAgain(t, scopedImageAttachmentAnnouncement(t, f, own, ref, true), ref, "", nil)
	})
	t.Run("6-stranded-own-library-entry", func(t *testing.T) {
		ref, _, err := library.UploadFixture("stranded-library-file.png", bytes.NewReader(png))
		require.NoError(t, err)
		path, _, err := library.ResolvePathWithCaller(ref, &own)
		require.NoError(t, err)
		_, id, parsed := media.ParseWorkspaceRef(ref)
		require.True(t, parsed)
		quarantine := filepath.Join(filepath.Dir(path), ".delete-"+id+"-00000000-0000-4000-8000-000000000034")
		require.NoError(t, os.Rename(path, quarantine), "preserve the actual bytes and leave the manifest association intact")
		library, err = medialibrary.New(config.OmnipusHomeDir(), own)
		require.NoError(t, err)
		_, _, err = library.ResolvePathWithCaller(ref, &own)
		require.ErrorIs(t, err, medialibrary.ErrEntryStranded)
		requireAgain(t, scopedImageAttachmentAnnouncement(t, f, own, ref, true), ref, "", nil)
	})
	t.Run("7-own-folder-cannot-be-announced-as-a-file", func(t *testing.T) {
		folder := filepath.Join(f.workDir, "own-directory")
		require.NoError(t, os.Mkdir(folder, 0o700))
		ref := loopImageAttachmentRef(t, f, folder, "own-directory.png", "image/png")
		requireAgain(t, scopedImageAttachmentAnnouncement(t, f, own, ref, true), "own-directory.png", "\n\n", []string{folder})
	})
}

func assertScopedUnavailableAnnouncement(t *testing.T, announcement, label, otherPath string) {
	t.Helper()
	require.Equal(t, "[attachment unavailable: "+label+"]", announcement,
		"only the reference label is allowed, with no preceding line break or uploaded-path announcement")
	assert.NotContains(t, announcement, "attach it again")
	assert.NotContains(t, announcement, otherPath, "no path in the other workspace may appear in the announcement")
}

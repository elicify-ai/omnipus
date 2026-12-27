//go:build linux || darwin

package tools

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/library"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func TestConnectedFolderDelete_LibraryAfterLinkRemovedMeasureOnly(t *testing.T) {
	w := cdelNewWorld(t, false, cdelOptions{mountName: cdelNamePlain})
	cdelSeedHost(t, w.host, false)

	lib, err := library.OpenRoot(w.home, w.wsID)
	require.NoError(t, err)
	before, err := lib.List("", false)
	require.NoError(t, err)
	beforeNames := make([]string, 0, len(before))
	for _, e := range before {
		beforeNames = append(beforeNames, e.Name)
	}
	beforeHas := cdelContains(beforeNames, w.mountName)
	require.Truef(t, beforeHas, "setup: connected folder must be listed before link removal: %v", beforeNames)

	require.NoError(t, os.Remove(w.link), "the test itself removes the workspace link (not a shell command)")
	after, err := lib.List("", false)
	require.NoError(t, err)
	afterNames := make([]string, 0, len(after))
	for _, e := range after {
		afterNames = append(afterNames, e.Name)
	}
	afterHas := cdelContains(afterNames, w.mountName)
	mountsBefore, _ := workspace.LoadMounts(w.home, w.wsID)
	delErr := workspace.DeleteMount(w.home, w.wsID, w.mountName)
	mountsAfter, _ := workspace.LoadMounts(w.home, w.wsID)

	t.Logf("library-row (measure only): before_list_has_mount=%v before_list_names=%v after_link_removed_list_has_mount=%v after_list_names=%v stored_connection_before_disconnect=%d disconnect_error=%v stored_connection_after_disconnect=%d",
		beforeHas, beforeNames, afterHas, afterNames, len(mountsBefore), delErr, len(mountsAfter))
}

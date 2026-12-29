//go:build linux || darwin

package tools

// A connected folder keeps its real name in the workspace. The shared table in
// src/components/library/testdata/mount-names.json is read by this Go test and
// by the page test, so both places that derive the name are checked against the
// same examples.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

type folderMountNameRow struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

type folderMountNameStoreRecord struct {
	WorkspaceID string            `json:"workspace_id"`
	Mounts      []workspace.Mount `json:"mounts,omitempty"`
}

func loadFolderMountNameTable(t *testing.T) []folderMountNameRow {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok, "runtime.Caller must locate the test file")
	path := filepath.Join(filepath.Dir(thisFile), "..", "..", "src", "components", "library", "testdata", "mount-names.json")
	data, err := os.ReadFile(path)
	require.NoErrorf(t, err, "read shared folder-name table %s", path)
	var rows []folderMountNameRow
	require.NoError(t, json.Unmarshal(data, &rows))
	require.NotEmpty(t, rows)
	return rows
}

func newFolderMountNameHome(t *testing.T) (home, wsID, work string) {
	t.Helper()
	home = t.TempDir()
	wsID = "ws-folder-real-name"
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID:        wsID,
		Name:      "Folder Real Name",
		Status:    "active",
		CreatedAt: now,
		UpdatedAt: now,
		CoreTeam:  []string{"agent-1"},
	}))
	var err error
	work, err = workspace.EnsureWorkDir(home, wsID)
	require.NoError(t, err)
	t.Setenv(config.EnvHome, home)
	return home, wsID, work
}

func folderMountNameLeaf(path string) string {
	return filepath.Base(filepath.Clean(path))
}

func folderMountNameWorkLinks(t *testing.T, work string) []string {
	t.Helper()
	entries, err := os.ReadDir(work)
	require.NoError(t, err)
	var links []string
	for _, entry := range entries {
		info, err := os.Lstat(filepath.Join(work, entry.Name()))
		require.NoError(t, err)
		if info.Mode()&os.ModeSymlink != 0 {
			links = append(links, entry.Name())
		}
	}
	return links
}

func requireFolderMountNameShape(t *testing.T, name string) {
	t.Helper()
	require.Truef(t, utf8.ValidString(name), "derived name must be valid UTF-8: %q", name)
	require.LessOrEqualf(t, utf8.RuneCountInString(name), 64, "derived name %q must be at most 64 characters", name)
	require.LessOrEqualf(t, len(name), 255, "derived name %q must be at most 255 bytes", name)
	require.NotContainsf(t, name, "/", "derived name %q must not contain a slash", name)
	require.NotContainsf(t, name, `\`, "derived name %q must not contain a backslash", name)
	require.NotContainsf(t, name, "..", "derived name %q must not contain ..", name)
	require.Falsef(t, strings.HasPrefix(name, "."), "derived name %q must not start with a dot", name)
	require.Falsef(t, strings.HasPrefix(name, "-"), "derived name %q must not start with a dash", name)
	require.Equalf(t, strings.TrimSpace(name), name, "derived name %q must not have spaces at the ends", name)
	for _, r := range name {
		require.Falsef(t, unicode.IsControl(r), "derived name %q must not contain a control character", name)
		require.Falsef(t, unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp),
			"derived name %q must not contain an invisible or direction character", name)
	}
}

func TestFolderMountName_SharedTableThroughRequestMount(t *testing.T) {
	rows := loadFolderMountNameTable(t)
	for i, row := range rows {
		t.Run(fmt.Sprintf("row-%02d", i+1), func(t *testing.T) {
			home, wsID, work := newFolderMountNameHome(t)
			tool := NewRequestMountTool(home)
			ctx := WithWorkspaceID(context.Background(), wsID)

			leaf := folderMountNameLeaf(row.Path)
			if leaf != strings.TrimSpace(leaf) {
				got := mountNameFromHostPath(row.Path)
				require.Equalf(t, row.Name, got, "path %q through helper", row.Path)
				requireFolderMountNameShape(t, got)

				host := filepath.Join(t.TempDir(), leaf)
				require.NoErrorf(t, os.MkdirAll(host, 0o755), "create folder %q", leaf)
				resolvedHost, err := filepath.EvalSymlinks(host)
				require.NoError(t, err)
				res := tool.Execute(ctx, map[string]any{
					"host_path": host,
					"reason":    "shared folder-name example",
				})
				// Row 26: three spaces name the parent folder after trimming, as on the release.
				if strings.TrimSpace(leaf) != "" {
					require.Truef(t, res.IsError, "connecting folder %q must be refused: %s", leaf, res.ForLLM)
					require.Containsf(t, res.ForLLM, "mount target is not an existing directory",
						"refusing folder %q must say the folder was not found: %s", leaf, res.ForLLM)
					require.Containsf(t, res.ForLLM, "no such file or directory",
						"refusing folder %q must say the folder was not found: %s", leaf, res.ForLLM)
				} else if res.IsError {
					require.Emptyf(t, folderMountNameWorkLinks(t, work), "refused connection of folder %q must not add a link in work/", leaf)
				}
				mounts, ok := workspace.LoadMounts(home, wsID)
				require.True(t, ok)
				for _, mount := range mounts {
					require.NotEqualf(t, resolvedHost, mount.HostPath,
						"folder %q must not be connected as mount %q", leaf, mount.Name)
				}
				links := folderMountNameWorkLinks(t, work)
				for _, link := range links {
					target, readErr := os.Readlink(filepath.Join(work, link))
					require.NoError(t, readErr)
					require.NotEqualf(t, resolvedHost, target,
						"work/%s must not point at folder %q", link, leaf)
				}
				if strings.TrimSpace(leaf) != "" {
					require.Emptyf(t, mounts, "path %q must not create a connected folder", row.Path)
					require.Emptyf(t, links, "path %q must not create a link in work/", row.Path)
				}
				return
			}

			if row.Name == "" {
				if row.Path == "/" || row.Path == "" {
					res := tool.Execute(ctx, map[string]any{
						"host_path": row.Path,
						"reason":    "shared folder-name example with no name",
					})
					require.Truef(t, res.IsError, "path %q must be refused with no folder name: %s", row.Path, res.ForLLM)
					mounts, ok := workspace.LoadMounts(home, wsID)
					require.True(t, ok)
					require.Emptyf(t, mounts, "path %q must not create a connected folder", row.Path)
					require.Emptyf(t, folderMountNameWorkLinks(t, work), "path %q must not create a link in work/", row.Path)
					return
				}
				host := filepath.Join(t.TempDir(), leaf)
				require.NoErrorf(t, os.MkdirAll(host, 0o755), "create folder %q", leaf)
				res := tool.Execute(ctx, map[string]any{
					"host_path": host,
					"reason":    "shared folder-name example with no name",
				})
				require.Truef(t, res.IsError, "connecting folder %q must be refused with no folder name: %s", leaf, res.ForLLM)
				mounts, ok := workspace.LoadMounts(home, wsID)
				require.True(t, ok)
				require.Emptyf(t, mounts, "path %q must not create a connected folder", row.Path)
				require.Emptyf(t, folderMountNameWorkLinks(t, work), "path %q must not create a link in work/", row.Path)
				return
			}

			if len([]byte(leaf)) > 255 {
				got := mountNameFromHostPath(row.Path)
				require.Equalf(t, row.Name, got, "path %q through helper (leaf too long for disk)", row.Path)
				requireFolderMountNameShape(t, got)
				return
			}
			host := filepath.Join(t.TempDir(), leaf)
			require.NoErrorf(t, os.MkdirAll(host, 0o755), "create folder %q", leaf)
			res := tool.Execute(ctx, map[string]any{
				"host_path": host,
				"reason":    "shared folder-name example",
			})
			require.Falsef(t, res.IsError, "connecting folder %q must succeed: %s", leaf, res.ForLLM)

			mounts, ok := workspace.LoadMounts(home, wsID)
			require.True(t, ok)
			require.Len(t, mounts, 1)
			require.Equalf(t, row.Name, mounts[0].Name, "path %q", row.Path)
			requireFolderMountNameShape(t, mounts[0].Name)

			resolvedHost, err := filepath.EvalSymlinks(host)
			require.NoError(t, err)
			require.Equal(t, resolvedHost, mounts[0].HostPath)

			link := filepath.Join(work, row.Name)
			info, err := os.Lstat(link)
			require.NoErrorf(t, err, "connected folder link must exist at work/%s", row.Name)
			require.Truef(t, info.Mode()&os.ModeSymlink != 0, "work/%s must be a symlink", row.Name)
			target, err := os.Readlink(link)
			require.NoError(t, err)
			require.Equal(t, resolvedHost, target)
		})
	}
}

func TestFolderMountName_ByteLimitThroughHelper(t *testing.T) {
	input := "/reports/" + strings.Repeat("\U0001F680", 64)
	got := mountNameFromHostPath(input)
	require.Equal(t, strings.Repeat("\U0001F680", 63), got,
		"64 four-byte characters must shorten to the most whole characters within 255 bytes")
	requireFolderMountNameShape(t, got)
}

func TestFolderMountName_DuplicateRealNameRefused(t *testing.T) {
	home, wsID, work := newFolderMountNameHome(t)
	tool := NewRequestMountTool(home)
	ctx := WithWorkspaceID(context.Background(), wsID)

	const folderName = "Fotos f\u00fcr Oma"
	firstHost := filepath.Join(t.TempDir(), "first", folderName)
	secondHost := filepath.Join(t.TempDir(), "second", folderName)
	require.NoError(t, os.MkdirAll(firstHost, 0o755))
	require.NoError(t, os.MkdirAll(secondHost, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(firstHost, "keep.txt"), []byte("first"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(secondHost, "keep.txt"), []byte("second"), 0o644))

	firstRes := tool.Execute(ctx, map[string]any{
		"host_path": firstHost,
		"reason":    "first connected folder",
	})
	require.Falsef(t, firstRes.IsError, "first folder must connect: %s", firstRes.ForLLM)
	firstResolved, err := filepath.EvalSymlinks(firstHost)
	require.NoError(t, err)

	mounts, ok := workspace.LoadMounts(home, wsID)
	require.True(t, ok)
	require.Len(t, mounts, 1)
	require.Equal(t, folderName, mounts[0].Name)
	require.Equal(t, firstResolved, mounts[0].HostPath)

	firstLink := filepath.Join(work, folderName)
	require.Truef(t, folderMountNameIsSymlink(t, firstLink), "work/%s must be a link to the first folder", folderName)
	beforeEntries := folderMountNameEntries(t, work)

	secondRes := tool.Execute(ctx, map[string]any{
		"host_path": secondHost,
		"reason":    "second connected folder with the same real name",
	})
	require.Truef(t, secondRes.IsError, "second folder with the same real name must be refused: %s", secondRes.ForLLM)
	require.Containsf(t, strings.ToLower(secondRes.ForLLM), "already",
		"refusal must say the name is already used: %q", secondRes.ForLLM)
	require.Containsf(t, secondRes.ForLLM, folderName,
		"refusal must name the folder being connected: %q", secondRes.ForLLM)

	mounts, ok = workspace.LoadMounts(home, wsID)
	require.True(t, ok)
	require.Len(t, mounts, 1)
	require.Equal(t, folderName, mounts[0].Name)
	require.Equal(t, firstResolved, mounts[0].HostPath)
	require.True(t, folderMountNameIsSymlink(t, firstLink))
	target, err := os.Readlink(firstLink)
	require.NoError(t, err)
	require.Equal(t, firstResolved, target)
	require.Equalf(t, beforeEntries, folderMountNameEntries(t, work), "second refusal must not change work/")

	firstKeep, err := os.ReadFile(filepath.Join(firstHost, "keep.txt"))
	require.NoError(t, err)
	require.Equal(t, "first", string(firstKeep))
	secondKeep, err := os.ReadFile(filepath.Join(secondHost, "keep.txt"))
	require.NoError(t, err)
	require.Equal(t, "second", string(secondKeep))
}

func TestFolderMountName_PreExistingMountKeepsStoredName(t *testing.T) {
	home, wsID, work := newFolderMountNameHome(t)
	const oldName = "Fotos-fuer-Oma"
	host := filepath.Join(t.TempDir(), "Fotos fuer Oma")
	require.NoError(t, os.MkdirAll(host, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(host, "keep.txt"), []byte("keep"), 0o644))
	resolvedHost, err := filepath.EvalSymlinks(host)
	require.NoError(t, err)

	storePath, err := workspace.MountStorePath(home, wsID)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(storePath), 0o700))
	record, err := json.MarshalIndent(folderMountNameStoreRecord{
		WorkspaceID: wsID,
		Mounts:      []workspace.Mount{{Name: oldName, HostPath: resolvedHost}},
	}, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(storePath, record, 0o600))
	oldLink := filepath.Join(work, oldName)
	require.NoError(t, os.Symlink(resolvedHost, oldLink))

	mounts, ok := workspace.LoadMounts(home, wsID)
	require.True(t, ok)
	require.Len(t, mounts, 1)
	require.Equal(t, oldName, mounts[0].Name)
	require.Equal(t, resolvedHost, mounts[0].HostPath)
	require.True(t, folderMountNameIsSymlink(t, oldLink))
	target, err := os.Readlink(oldLink)
	require.NoError(t, err)
	require.Equal(t, resolvedHost, target)

	realLink := filepath.Join(work, "Fotos fuer Oma")
	_, err = os.Lstat(realLink)
	require.Truef(t, errors.Is(err, os.ErrNotExist), "existing mount must not be renamed to the real folder name: err=%v", err)
	keep, err := os.ReadFile(filepath.Join(host, "keep.txt"))
	require.NoError(t, err)
	require.Equal(t, "keep", string(keep))
}

func folderMountNameIsSymlink(t *testing.T, path string) bool {
	t.Helper()
	info, err := os.Lstat(path)
	require.NoError(t, err)
	return info.Mode()&os.ModeSymlink != 0
}

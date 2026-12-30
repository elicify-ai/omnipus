package session

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"
)

func savingMissingMetaTree(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			out = append(out, rel+"/")
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		out = append(out, fmt.Sprintf("%s %d %s %x", rel, len(data), info.Mode().Perm(), sum))
		return nil
	})
	require.NoError(t, err)
	sort.Strings(out)
	return out
}

func savingMissingMetaCopyTree(t *testing.T, src, dst string) {
	t.Helper()
	entries, err := os.ReadDir(src)
	require.NoError(t, err)
	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			require.NoError(t, os.MkdirAll(dstPath, 0o700))
			savingMissingMetaCopyTree(t, srcPath, dstPath)
			continue
		}
		info, err := entry.Info()
		require.NoError(t, err)
		data, err := os.ReadFile(srcPath)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(dstPath, data, info.Mode().Perm()))
	}
}

func TestMissingMetaFolderAcceptsNextEntryAndReadWritesNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		task bool
	}{
		{name: "chat folder"},
		{name: "task run", task: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srcDir := t.TempDir()
			src := savingRestart(t, srcDir, nil)
			var sid string
			if tc.task {
				parent, err := src.NewSession(SessionTypeChat, "webchat", "mia")
				require.NoError(t, err)
				sid = "task:task-42"
				_, err = src.CreateSessionWithID(sid, parent.ID, SessionTypeChat, "webchat", "mia")
				require.NoError(t, err)
				historyArchiveDay(t, src, sid, "2026-02-03")
			} else {
				sid = savingNewChat(t, src)
			}
			seed := savingAppendModel(t, src, sid, userMsg("seed"), ViewMembershipBoth)
			transcriptInfo, err := os.Stat(filepath.Join(savingSessionDir(src, sid), archiveCurrentFile))
			require.NoError(t, err)
			savingWaitPublishedEnd(t, src, sid, "2026-02-03", transcriptInfo.Size())
			require.NoError(t, src.Close())

			targetDir := t.TempDir()
			targetSessionDir := filepath.Join(targetDir, sid)
			require.NoError(t, os.MkdirAll(targetSessionDir, 0o700))
			srcEntries, err := os.ReadDir(filepath.Join(srcDir, sid))
			require.NoError(t, err)
			for _, entry := range srcEntries {
				if entry.Name() == "meta.json" || entry.Name() == archiveBackendMetaFile {
					continue
				}
				srcPath := filepath.Join(srcDir, sid, entry.Name())
				dstPath := filepath.Join(targetSessionDir, entry.Name())
				if entry.IsDir() {
					require.NoError(t, os.MkdirAll(dstPath, 0o700))
					savingMissingMetaCopyTree(t, srcPath, dstPath)
					continue
				}
				info, infoErr := entry.Info()
				require.NoError(t, infoErr)
				data, readErr := os.ReadFile(srcPath)
				require.NoError(t, readErr)
				require.NoError(t, os.WriteFile(dstPath, data, info.Mode().Perm()))
			}

			metaPath := filepath.Join(targetSessionDir, "meta.json")
			backendMetaPath := filepath.Join(targetSessionDir, archiveBackendMetaFile)
			_, statErr := os.Stat(metaPath)
			require.True(t, errors.Is(statErr, os.ErrNotExist), "fixture must have no meta.json")
			_, statErr = os.Stat(backendMetaPath)
			require.True(t, errors.Is(statErr, os.ErrNotExist), "fixture must have no backend_meta.json")

			s := savingRestart(t, targetDir, nil)
			t.Cleanup(func() { _ = s.Close() })
			before := savingMissingMetaTree(t, targetSessionDir)
			view, err := s.WindowView(context.Background(), sid)
			require.NoError(t, err, "reading a chat without meta.json must succeed")
			require.Len(t, view.Live, 1)
			require.Equal(t, 0, view.Live[0].Ordinal)
			require.Equal(t, "seed", view.Live[0].Message.Content)
			require.Equal(t, seed.Addr, view.Live[0].Addr)
			require.Equal(t, before, savingMissingMetaTree(t, targetSessionDir), "reading a chat without meta.json must write nothing into its folder")
			_, statErr = os.Stat(backendMetaPath)
			require.True(t, errors.Is(statErr, os.ErrNotExist), "a read must not create backend_meta.json")

			slot, appendedView, err := s.AppendModelMessage(context.Background(), sid, ModelAppend{
				Message: userMsg("next entry"), ViewMembership: ViewMembershipBoth, Source: EntrySource{Kind: "user"}, AgentID: "mia",
			})
			require.NoError(t, err, "a folder without meta.json must accept the next model entry")
			require.Equal(t, 1, slot.Ordinal)
			require.Equal(t, "next entry", slot.Message.Content)
			require.Len(t, appendedView.Live, 2)
			require.Equal(t, 0, appendedView.Live[0].Ordinal)
			require.Equal(t, "seed", appendedView.Live[0].Message.Content)
			require.Equal(t, seed.Addr, appendedView.Live[0].Addr)
			require.Equal(t, 1, appendedView.Live[1].Ordinal)
			require.Equal(t, "next entry", appendedView.Live[1].Message.Content)
			require.Equal(t, slot.Addr, appendedView.Live[1].Addr)
			require.NoError(t, s.WaitSaved(context.Background(), sid), "the accepted entry must confirm on disk")
			fresh, err := s.WindowView(context.Background(), sid)
			require.NoError(t, err)
			require.Len(t, fresh.Live, 2)
			require.Equal(t, "seed", fresh.Live[0].Message.Content)
			require.Equal(t, seed.Addr, fresh.Live[0].Addr)
			require.Equal(t, "next entry", fresh.Live[1].Message.Content)
			require.Equal(t, slot.Addr, fresh.Live[1].Addr)

			_, statErr = os.Stat(backendMetaPath)
			require.NoError(t, statErr, "backend_meta.json must appear at the next real change")
			_, statErr = os.Stat(metaPath)
			require.True(t, errors.Is(statErr, os.ErrNotExist), "a model entry must not create meta.json")
		})
	}
}

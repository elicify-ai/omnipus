// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// rename_three_doors_test.go — the Library rename endpoint, knowledge_rename
// and knowledge_restructure all start a rename through the same engine, so on
// identical invented notes they must produce the same file bytes.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const renameDoorIndexBefore = "---\n" +
	"meta:\n" +
	"  name: '[[Folder/Name]]'\n" +
	"---\n" +
	"\n" +
	"`stray\n" +
	"\n" +
	"[[Folder/Name]]\n" +
	"\n" +
	"| [[Folder/Name\\|shown]] | tail |\n" +
	"\n" +
	"Escaped \\[[Folder/Name]] stays.\n"

const renameDoorIndexAfter = "---\n" +
	"meta:\n" +
	"  name: '[[Folder/New]]'\n" +
	"---\n" +
	"\n" +
	"`stray\n" +
	"\n" +
	"[[Folder/New]]\n" +
	"\n" +
	"| [[Folder/New\\|shown]] | tail |\n" +
	"\n" +
	"Escaped \\[[Folder/Name]] stays.\n"

func seedRenameDoorVault(t *testing.T, api *restAPI, ws, dirName, displayName string) string {
	t.Helper()
	vault := filepath.Join(workDir(api, ws), dirName)
	makeKnowledgeBase(t, vault, displayName)
	writeNote(t, vault, "Folder/Name.md", "# Name\n\n## Part\n")
	writeNote(t, vault, "Index.md", renameDoorIndexBefore)
	return vault
}

func readRenameDoorIndex(t *testing.T, vault string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(vault, "Index.md"))
	require.NoError(t, err)
	return string(raw)
}

func assertRenameDoorMoved(t *testing.T, vault string) {
	t.Helper()
	_, err := os.Stat(filepath.Join(vault, "Folder", "New.md"))
	require.NoError(t, err, "the note must exist at the new name")
	_, err = os.Stat(filepath.Join(vault, "Folder", "Name.md"))
	require.True(t, errors.Is(err, os.ErrNotExist), "the old name must be gone")
}

func findAuthoringTool(t *testing.T, deps knowledge.AuthoringDeps, name string) tools.Tool {
	t.Helper()
	for _, tool := range knowledge.AuthoringTools(deps) {
		if tool.Name() == name {
			return tool
		}
	}
	t.Fatalf("tool %q is not registered", name)
	return nil
}

// TestRename_AllThreeDoorsProduceTheSameFile asserts that a Library rename,
// knowledge_rename and knowledge_restructure each leave the linking note with
// the expected bytes, identical across all three doors, on one invented file
// carrying every spelling.
func TestRename_AllThreeDoorsProduceTheSameFile(t *testing.T) {
	api, ws := buildLibraryTestAPI(t)

	// Door 1: the Library rename endpoint.
	restVault := seedRenameDoorVault(t, api, ws, "vault-rest", "Vault Rest")
	w := libPostJSON(t, api, "/api/v1/library/"+ws+"/rename",
		`{"from":"vault-rest/Folder/Name.md","to":"vault-rest/Folder/New.md"}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assertRenameDoorMoved(t, restVault)
	fromRest := readRenameDoorIndex(t, restVault)

	// Doors 2 and 3: the agent tools.
	renameDeps := knowledge.AuthoringDeps{
		Home:  api.homePath,
		Audit: knowledge.AuthorAuditFunc(func(knowledge.AuthorAuditRecord) {}),
	}
	ctx := tools.WithWorkspaceID(tools.WithAgentID(context.Background(), "mia"), ws)

	renameVault := seedRenameDoorVault(t, api, ws, "vault-rename-tool", "Vault Rename Tool")
	res := findAuthoringTool(t, renameDeps, "knowledge_rename").Execute(ctx, map[string]any{
		"collection": "Vault Rename Tool", "path": "Folder/Name.md", "new_name": "New",
	})
	require.False(t, res.IsError, res.ForLLM)
	assertRenameDoorMoved(t, renameVault)
	fromRenameTool := readRenameDoorIndex(t, renameVault)

	restructureVault := seedRenameDoorVault(t, api, ws, "vault-restructure-tool", "Vault Restructure Tool")
	res = knowledge.NewRestructureTool(renameDeps).Execute(ctx, map[string]any{
		"op": "rename", "collection": "Vault Restructure Tool", "path": "Folder/Name.md", "new_name": "New",
	})
	require.False(t, res.IsError, res.ForLLM)
	assertRenameDoorMoved(t, restructureVault)
	fromRestructureTool := readRenameDoorIndex(t, restructureVault)

	require.Equal(t, renameDoorIndexAfter, fromRest, "Library rename endpoint bytes")
	require.Equal(t, fromRest, fromRenameTool, "knowledge_rename must match the Library result")
	require.Equal(t, fromRest, fromRestructureTool, "knowledge_restructure must match the Library result")
}

func seedUncertainLibraryVault(t *testing.T, api *restAPI, ws, dirName, displayName string, uncertain bool) string {
	t.Helper()
	vault := filepath.Join(workDir(api, ws), dirName)
	makeKnowledgeBase(t, vault, displayName)
	writeNote(t, vault, "Folder/Seed.md", "# Seed\n\n## Part\n")
	if uncertain {
		writeNote(t, vault, "links.md", "Clear [[Folder/Seed]] and unclear [[Seed\n")
	} else {
		writeNote(t, vault, "links.md", "Clear [[Folder/Seed]]\n")
	}
	return vault
}

func decodeLibraryAnswer(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var answer map[string]any
	require.NoError(t, json.Unmarshal(body, &answer), "response body: %s", string(body))
	return answer
}

func assertLibraryEntryAnswer(t *testing.T, answer map[string]any, wantPath, wantName string) {
	t.Helper()
	assert.Equal(t, wantPath, answer["path"])
	assert.Equal(t, wantName, answer["name"])
	assert.Equal(t, false, answer["is_dir"])
	assert.Equal(t, false, answer["is_hidden"])
	assert.Equal(t, true, answer["is_text_editable"])
	assert.Contains(t, answer, "modified_at")
	assert.Contains(t, answer, "size")
}

// TestRename_LibraryRenameAndMoveAnswersNameUncertainNotes covers the Library
// rename and move answers: when a note may still use the old name the JSON
// answer carries notes_with_uncertain_links with the note's workspace-relative
// path, alongside the entry fields as before; when every link is clear the
// list is left out.
func TestRename_LibraryRenameAndMoveAnswersNameUncertainNotes(t *testing.T) {
	api, ws := buildLibraryTestAPI(t)

	t.Run("rename with an uncertain note lists it", func(t *testing.T) {
		vault := seedUncertainLibraryVault(t, api, ws, "vault-rename-uncertain", "Vault Rename Uncertain", true)
		w := libPostJSON(t, api, "/api/v1/library/"+ws+"/rename",
			`{"from":"vault-rename-uncertain/Folder/Seed.md","to":"vault-rename-uncertain/Folder/New.md"}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		answer := decodeLibraryAnswer(t, w.Body.Bytes())
		assertLibraryEntryAnswer(t, answer, "vault-rename-uncertain/Folder/New.md", "New.md")
		assert.Equal(t, []any{"vault-rename-uncertain/links.md"}, answer["notes_with_uncertain_links"])
		assertRenameDoorMoved(t, vault)
	})

	t.Run("rename without an uncertain note leaves the list out", func(t *testing.T) {
		seedUncertainLibraryVault(t, api, ws, "vault-rename-clear", "Vault Rename Clear", false)
		w := libPostJSON(t, api, "/api/v1/library/"+ws+"/rename",
			`{"from":"vault-rename-clear/Folder/Seed.md","to":"vault-rename-clear/Folder/New.md"}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		answer := decodeLibraryAnswer(t, w.Body.Bytes())
		assertLibraryEntryAnswer(t, answer, "vault-rename-clear/Folder/New.md", "New.md")
		_, present := answer["notes_with_uncertain_links"]
		assert.False(t, present, "notes_with_uncertain_links must be left out when empty")
	})

	t.Run("move with an uncertain note lists it", func(t *testing.T) {
		vault := seedUncertainLibraryVault(t, api, ws, "vault-move-uncertain", "Vault Move Uncertain", true)
		body := fmt.Sprintf(`{"from_workspace_id":"%s","from_path":"vault-move-uncertain/Folder/Seed.md","to_workspace_id":"%s","to_path":"vault-move-uncertain/Folder/New.md"}`, ws, ws)
		w := libPostJSON(t, api, "/api/v1/library/move", body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		answer := decodeLibraryAnswer(t, w.Body.Bytes())
		assertLibraryEntryAnswer(t, answer, "vault-move-uncertain/Folder/New.md", "New.md")
		assert.Equal(t, []any{"vault-move-uncertain/links.md"}, answer["notes_with_uncertain_links"])
		assertRenameDoorMoved(t, vault)
	})

	t.Run("move without an uncertain note leaves the list out", func(t *testing.T) {
		seedUncertainLibraryVault(t, api, ws, "vault-move-clear", "Vault Move Clear", false)
		body := fmt.Sprintf(`{"from_workspace_id":"%s","from_path":"vault-move-clear/Folder/Seed.md","to_workspace_id":"%s","to_path":"vault-move-clear/Folder/New.md"}`, ws, ws)
		w := libPostJSON(t, api, "/api/v1/library/move", body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		answer := decodeLibraryAnswer(t, w.Body.Bytes())
		assertLibraryEntryAnswer(t, answer, "vault-move-clear/Folder/New.md", "New.md")
		_, present := answer["notes_with_uncertain_links"]
		assert.False(t, present, "notes_with_uncertain_links must be left out when empty")
	})
}

package omnpkg_test

// b4_connector_existing_test.go — B4T-07: Replace and Merge of an MCP
// server (B4C-30 to B4C-33; spec-b4 scenarios RM1 to RM5).

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func githubHere() config.MCPServerConfig {
	return config.MCPServerConfig{
		Enabled: true, Command: "old-cmd",
		EnvRefs: map[string]string{"GITHUB_TOKEN": "mcp_github_GITHUB_TOKEN", "OTHER": "mcp_github_OTHER"},
	}
}

func existingHost(t *testing.T, mode string) *credHost {
	h := newCredHost(t)
	h.Config.Tools.MCP.Servers["github"] = githubHere()
	h.Credentials = []string{"mcp_github_GITHUB_TOKEN", "mcp_github_OTHER"}
	h.RunCtx.Mode = mode
	return h
}

func TestB4ReplaceKeepsKeysByName(t *testing.T) {
	h := existingHost(t, omnpkg.ItemActionReplace)
	rec := stdioRecord("GitHub", "GITHUB_TOKEN", "NEW_KEY")
	rec.Command = "new-cmd"
	kp, _, err := planConnectors(t, h, rec)
	require.NoError(t, err)
	require.Len(t, kp.Items, 1)
	it := kp.Items[0]
	require.Equal(t, omnpkg.ItemActionReplace, it.Action)
	require.Equal(t, "github", it.Target)
	require.Equal(t, fingerprint(t, "github", githubHere()), it.TargetRevision)
	require.Equal(t, []string{"cred:mcp_github_NEW_KEY"}, it.Pending, "only the new name is import-owned")
	row := kp.Rows[0]
	require.Equal(t, omnpkg.RowActionReplace, row.Action)
	require.Equal(t, "github", row.TargetName)
	require.NoError(t, omnpkg.CheckRowTargetName(row))
	require.Equal(t, []string{"NEW_KEY"}, row.SecretNames)
	require.Equal(t, "github", kp.Renames.Connectors["GitHub"])

	items, err := planAndWrite(t, h, rec)
	require.NoError(t, err)
	got := h.Config.Tools.MCP.Servers["github"]
	require.Equal(t, "new-cmd", got.Command)
	require.False(t, got.Enabled)
	require.Equal(t, map[string]string{"GITHUB_TOKEN": "mcp_github_GITHUB_TOKEN", "NEW_KEY": "mcp_github_NEW_KEY"}, got.EnvRefs)
	require.Equal(t, omnpkg.ItemStateWritten, items[0].State)
	require.Equal(t, fingerprint(t, "github", got), items[0].WrittenFingerprint)
	require.NotEmpty(t, items[0].Before)
	require.Equal(t, items[0].Before, lastCheckpoint(t, h.fakeHost, items[0].Ref).Before)

	// before-image: exact entry, one private file
	r, err := h.RunCtx.Private.Open(items[0].Before)
	require.NoError(t, err)
	var before config.MCPServerConfig
	require.NoError(t, json.NewDecoder(r).Decode(&before))
	require.Equal(t, githubHere(), before)
}

// A new key name whose derived reference is already a stored credential
// (put there by someone else) is used but never claimed by the import, so
// undo cannot delete a key the import did not create.
func TestB4ReplaceStoredRefNotOwned(t *testing.T) {
	h := existingHost(t, omnpkg.ItemActionReplace)
	h.Credentials = append(h.Credentials, "mcp_github_NEW_KEY")
	kp, _, err := planConnectors(t, h, stdioRecord("GitHub", "GITHUB_TOKEN", "NEW_KEY"))
	require.NoError(t, err)
	require.Len(t, kp.Items, 1)
	require.Empty(t, kp.Items[0].Pending, "a stored name the import did not create is not import-owned")
}

func TestB4ReplaceKeepsLiterals(t *testing.T) {
	h := newCredHost(t)
	h.RunCtx.Mode = omnpkg.ItemActionReplace
	h.Config.Tools.MCP.Servers["github"] = config.MCPServerConfig{
		Command: "x", Env: map[string]string{"T": "lit", "GONE": "v"}, EnvRefs: map[string]string{"T": "mcp_github_T"},
	}
	items, err := planAndWrite(t, h, stdioRecord("github", "T"))
	require.NoError(t, err)
	got := h.Config.Tools.MCP.Servers["github"]
	require.Equal(t, map[string]string{"T": "lit"}, got.Env, "literal kept by name, a name only the target had is dropped")
	require.Equal(t, map[string]string{"T": "mcp_github_T"}, got.EnvRefs)
	require.Empty(t, items[0].Pending)
	raw, err := json.Marshal(h.Checkpoints)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "lit", "no value in the journal")
}

func TestB4MergeNoWrite(t *testing.T) {
	h := existingHost(t, omnpkg.ItemActionMerge)
	kp, _, err := planConnectors(t, h, stdioRecord("github", "GITHUB_TOKEN"))
	require.NoError(t, err)
	require.Equal(t, omnpkg.ItemActionMerge, kp.Items[0].Action)
	require.Equal(t, "github", kp.Renames.Connectors["github"])
	require.Equal(t, []string{"Kept as it is. The imported agents use it."}, kp.Rows[0].Details)

	items, err := planAndWrite(t, h, stdioRecord("github", "GITHUB_TOKEN"))
	require.NoError(t, err)
	require.Equal(t, githubHere(), h.Config.Tools.MCP.Servers["github"], "byte-identical")
	require.Equal(t, omnpkg.ItemStateUnchanged, items[0].State)
	require.Empty(t, items[0].WrittenFingerprint)
	ok, err := connectorKindUnderTest(t).Present(context.Background(), h, *items[0])
	require.NoError(t, err)
	require.True(t, ok, "an unchanged merge is complete")
	require.NoError(t, connectorKindUnderTest(t).Undo(context.Background(), h, *items[0]))
	require.Equal(t, githubHere(), h.Config.Tools.MCP.Servers["github"], "undo of a merge does nothing")
}

func TestB4ReplaceTargetChanged(t *testing.T) {
	for _, mode := range []string{omnpkg.ItemActionReplace, omnpkg.ItemActionMerge} {
		t.Run(mode, func(t *testing.T) {
			h := existingHost(t, mode)
			kp, p, err := planConnectors(t, h, stdioRecord("github", "GITHUB_TOKEN"))
			require.NoError(t, err)
			e := h.Config.Tools.MCP.Servers["github"]
			e.URL = "https://changed.example"
			h.Config.Tools.MCP.Servers["github"] = e
			err = connectorKindUnderTest(t).Write(context.Background(), h, &kp.Items[0], p)
			require.Equal(t, omnpkg.CodeTargetChanged, omnpkg.CodeOf(err))
			require.Equal(t, omnpkg.ItemStateRefused, kp.Items[0].State)
			require.Equal(t, e, h.Config.Tools.MCP.Servers["github"], "nothing of github changed")
		})
	}
}

func TestB4ReplaceUndoRestoresExactly(t *testing.T) {
	h := existingHost(t, omnpkg.ItemActionReplace)
	items, err := planAndWrite(t, h, stdioRecord("github", "GITHUB_TOKEN", "NEW_KEY"))
	require.NoError(t, err)
	e := h.Config.Tools.MCP.Servers["github"]
	e.Enabled = true // the person switched it on after the import
	h.Config.Tools.MCP.Servers["github"] = e
	require.NoError(t, connectorKindUnderTest(t).Undo(context.Background(), h, *items[0]))
	require.Equal(t, githubHere(), h.Config.Tools.MCP.Servers["github"])
	require.Equal(t, []string{"mcp_github_NEW_KEY"}, h.DeletedCredentials, "only the new name; the target's own refs stay")
	require.Equal(t, 1, h.ReconcileCalls)
	ok, err := connectorKindUnderTest(t).Present(context.Background(), h, *items[0])
	require.NoError(t, err)
	require.False(t, ok, "a replace no longer holding what it wrote is not complete")
}

func TestB4ReplaceUndoReconcilesOff(t *testing.T) {
	h := newCredHost(t)
	h.RunCtx.Mode = omnpkg.ItemActionReplace
	off := config.MCPServerConfig{Enabled: false, Command: "x"}
	h.Config.Tools.MCP.Servers["github"] = off
	items, err := planAndWrite(t, h, stdioRecord("github"))
	require.NoError(t, err)
	e := h.Config.Tools.MCP.Servers["github"]
	e.Enabled = true
	h.Config.Tools.MCP.Servers["github"] = e
	require.NoError(t, connectorKindUnderTest(t).Undo(context.Background(), h, *items[0]))
	require.Equal(t, off, h.Config.Tools.MCP.Servers["github"])
	require.Equal(t, 1, h.ReconcileCalls, "restoring off over a running server must reconcile")
}

func TestB4ReplaceUndoBeforeImageMissing(t *testing.T) {
	h := existingHost(t, omnpkg.ItemActionReplace)
	items, err := planAndWrite(t, h, stdioRecord("github"))
	require.NoError(t, err)
	require.NoError(t, h.RunCtx.Private.Remove(items[0].Before))
	err = connectorKindUnderTest(t).Undo(context.Background(), h, *items[0])
	require.ErrorContains(t, err, "before_image_missing:"+items[0].Ref)
}

func TestB4ConnectorMatchRules(t *testing.T) {
	ambiguous := func(mode string) *credHost {
		h := newCredHost(t)
		h.RunCtx.Mode = mode
		h.Config.Tools.MCP.Servers["svc"] = config.MCPServerConfig{Command: "a"}
		h.Config.Tools.MCP.Servers["SVC"] = config.MCPServerConfig{Command: "b"}
		return h
	}
	ref := "connector:" + omnpkg.ConnectorSourceID("svc")

	t.Run("many, no pick", func(t *testing.T) {
		_, _, err := planConnectors(t, ambiguous(omnpkg.ItemActionReplace), stdioRecord("svc"))
		require.Equal(t, omnpkg.CodeTargetAmbiguous, omnpkg.CodeOf(err))
	})
	t.Run("many, picked", func(t *testing.T) {
		h := ambiguous(omnpkg.ItemActionReplace)
		h.RunCtx.Decisions = map[string]omnpkg.Decision{ref: {Action: omnpkg.ItemActionReplace, TargetID: "SVC"}}
		kp, _, err := planConnectors(t, h, stdioRecord("svc"))
		require.NoError(t, err)
		require.Equal(t, "SVC", kp.Items[0].Target)
		require.Len(t, kp.Rows[0].TargetChoices, 2)
	})
	t.Run("not a candidate", func(t *testing.T) {
		h := ambiguous(omnpkg.ItemActionReplace)
		h.RunCtx.Decisions = map[string]omnpkg.Decision{ref: {Action: omnpkg.ItemActionReplace, TargetID: "other"}}
		_, _, err := planConnectors(t, h, stdioRecord("svc"))
		require.Equal(t, omnpkg.CodeTargetNotAllowed, omnpkg.CodeOf(err))
	})
	t.Run("explicit add as new", func(t *testing.T) {
		h := ambiguous(omnpkg.ItemActionReplace)
		h.RunCtx.Decisions = map[string]omnpkg.Decision{ref: {Action: omnpkg.ItemActionAdd}}
		kp, _, err := planConnectors(t, h, stdioRecord("svc"))
		require.NoError(t, err)
		require.Equal(t, omnpkg.ItemActionAdd, kp.Items[0].Action)
		require.Equal(t, "svc-imported", kp.Items[0].Target)
	})
	t.Run("mode new adds", func(t *testing.T) {
		kp, _, err := planConnectors(t, existingHost(t, "new"), stdioRecord("github"))
		require.NoError(t, err)
		require.Equal(t, omnpkg.ItemActionAdd, kp.Items[0].Action)
		require.Equal(t, "github-imported", kp.Items[0].Target)
	})
	t.Run("picked twice", func(t *testing.T) {
		h := existingHost(t, omnpkg.ItemActionMerge)
		_, _, err := planConnectors(t, h, stdioRecord("github"), stdioRecord("GITHUB"))
		require.Equal(t, omnpkg.CodeTargetAmbiguous, omnpkg.CodeOf(err))
		require.Contains(t, err.Error(), omnpkg.TargetReasonPickedTwice)
	})
}

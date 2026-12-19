package gateway

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Traces to: /workspace/logs/1094/spec-b6-workspace.md line 191 (D6-12), line 235 (B6W-19), lines 434–438, line 534.
// Given config removal was durable before a crash, the immutable manifest still names the actual secrets to remove.
func TestB6DeleteWorkspaceManifestCredentialExactKeys(t *testing.T) {
	f := newB6DeleteFixture(t, 1)
	historical := "historical-mail-credential." + f.id
	notInManifest := historical + ".not-in-manifest"
	for key, value := range map[string]string{historical: "historical-password", notInManifest: "unrelated-password"} {
		// B6-S-11c, spec-b6-workspace.md lines 434–438: credentials persist after their configuration was removed.
		require.NoError(t, f.api.credStore.Set(key, value))
	}
	delete(f.api.agentLoop.GetConfig().Mailboxes["mia"], f.id)
	raw, err := json.Marshal(f.api.agentLoop.GetConfig())
	// B6-S-11c, spec-b6-workspace.md lines 434–438: persist the configuration-before-credential crash boundary.
	require.NoError(t, err)
	b6Write(t, f.api.configPath(), raw)
	manifest := append(append([]string(nil), f.manifest...), "mailbox:"+historical)
	original := append([]string(nil), manifest...)
	// oracle: lead brief / BE1 a->d (field a removed from packageHost and packageWorkspaceAccess, BE1 production commit follows); existing behavior oracle retained.
	_, err = f.api.newPackageHost("alice", nil).Workspaces().DeleteWorkspace(context.Background(), f.id, "", manifest, nil)
	// B6W-19, spec-b6-workspace.md line 235: all exact manifest keys are removed, even without config entries.
	assert.NoError(t, err)
	store := credentials.NewStore(filepath.Join(f.api.homePath, "credentials.json"))
	// B6W-19, spec-b6-workspace.md line 235: reopen for a durable read-back, not an in-memory names check.
	require.NoError(t, store.UnlockWithKey(f.key))
	defer store.Close()
	for _, key := range []string{f.credential, historical} {
		value, readErr := store.Get(key)
		var missing *credentials.NotFoundError
		// B6W-19, spec-b6-workspace.md line 235: only the typed missing-key result proves deletion.
		if assert.ErrorAs(t, readErr, &missing, key) {
			// B6W-19, spec-b6-workspace.md line 235: the missing key is the exact string from the manifest.
			assert.Equal(t, key, missing.Name)
		}
		// B6W-19, spec-b6-workspace.md line 235: removed credentials must not still yield their secret values.
		assert.Empty(t, value, key)
	}
	value, readErr := store.Get(notInManifest)
	// B6W-19, spec-b6-workspace.md line 235: a similar prefix is not permission to delete another key.
	require.NoError(t, readErr)
	// B6W-19, spec-b6-workspace.md line 235: preserve the unrelated key's actual value.
	assert.Equal(t, "unrelated-password", value)
	// D6-12, spec-b6-workspace.md line 191: a resumed caller reuses the same immutable manifest.
	assert.Equal(t, original, manifest)
}

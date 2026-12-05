package gateway

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// oracle: lead-approved S2D R2 (5 Dec), CA103 point 4, CA110 and corrected
// CA115: absence of a running loop is a successful reconcile no-op. The
// 13086806c implementation disagrees; do not adopt its error as the oracle.
func TestB6HostS2DR2NoLoopIsNoOp(t *testing.T) {
	t.Log("oracle: lead-approved S2D R2 + CA103/110/corrected115: no loop is not a failed pass")
	// oracle: lead brief / BE1 a->d (field a removed from packageHost and packageWorkspaceAccess, BE1 production commit follows); existing behavior oracle retained.
	h := (&restAPI{}).newPackageHost("", nil)
	require.NotPanics(t, func() {
		require.NoError(t, h.ReconcileMCP(), "R2: no loop means no pass to fail, not an unavailable-service error")
	})
}

// oracle: lead-approved S2D D4, Host.DeleteCredentials I29 and CA113's
// ProgramOwnedError/idempotence rules: a successful earlier deletion followed
// by a protected-name failure is unknown, never done. Inspect the real file.
func TestB6HostS2DD4PartialDeleteNeverReportsDone(t *testing.T) {
	t.Log("oracle: lead-approved S2D D4 + Host.DeleteCredentials I29 + CA113: partial batch failure is unknown and retains ProgramOwnedError")
	f := newB6LiveHostFixture(t)
	const good = "host_s2d_good"
	const protected = "program.host_s2d"
	const protectedValue = "synthetic-program-s2d-value"
	require.NoError(t, f.api.credStore.Set(good, "synthetic-s2d-good-value"))
	generation, err := f.api.credStore.CommitProgramCredential(protected, protectedValue, nil)
	require.NoError(t, err, "D4 fixture: create a genuine program-owned entry")
	value, gotGeneration, err := credentials.ReadProgramCredential(f.api.credStore, protected)
	require.NoError(t, err, "D4 fixture: protected credential is actually readable before deletion")
	require.Equal(t, protectedValue, value)
	require.Equal(t, generation, gotGeneration)
	require.ErrorIs(t, f.api.credStore.Delete(protected), credentials.ErrProgramOwned,
		"D4 instrument: ordinary store deletion must really refuse the protected entry")

	wr, err := f.host.DeleteCredentials([]string{good, protected})
	require.ErrorIs(t, err, credentials.ErrProgramOwned, "D4: preserve the guarded store error after deleting the earlier good name")
	var owned *credentials.ProgramOwnedError
	require.ErrorAs(t, err, &owned, "D4: preserve the concrete protected-reference error")
	assert.Equal(t, protected, owned.Reference)
	assert.Equal(t, omnpkg.PersistenceUnknown, wr.Persistence, "D4: earlier durable removal plus failure is unknown, never done or none")

	reopened := credentials.NewStore(filepath.Join(f.api.homePath, "credentials.json"))
	require.NoError(t, reopened.UnlockWithKey(f.key), "D4: independently reopen the actual encrypted file")
	t.Cleanup(reopened.Close)
	names, err := reopened.List()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"host_fixture_control", protected}, names,
		"D4: earlier good name is absent; protected and unrelated control are retained exactly")
	control, err := reopened.Get("host_fixture_control")
	require.NoError(t, err)
	assert.Equal(t, "synthetic-control-value", control, "D4: unrelated control value remains unchanged")
	value, gotGeneration, err = credentials.ReadProgramCredential(reopened, protected)
	require.NoError(t, err)
	assert.Equal(t, protectedValue, value, "D4: protected value survives the partial batch")
	assert.Equal(t, generation, gotGeneration, "D4: protected binding generation is unchanged")
}

// oracle: lead-approved S2D R1a / Q1=A (5 Dec): a failed reconcile pass
// must remain an error at the Host boundary. The existing concrete loop has no
// pass injection seam; use its documented real discovery-misconfiguration
// failure, not a fake Host or a synthetic server connection failure.
func TestB6HostS2DR1aPropagatesRealPassFailure(t *testing.T) {
	t.Log("oracle: lead-approved S2D R1a, Q1=A: preserve a real failing discovery pass's error")
	f := newB6LiveHostFixture(t)
	t.Setenv(config.EnvHome, f.api.homePath)
	cfg := f.api.agentLoop.GetConfig()
	cfg.Tools.MCP.Enabled = true
	cfg.Tools.MCP.Discovery.Enabled = true
	cfg.Tools.MCP.Discovery.UseBM25 = false
	cfg.Tools.MCP.Discovery.UseRegex = false
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"s2d-discovery-control": {Enabled: true, Type: "http", URL: "https://synthetic.invalid/s2d"},
	}
	// The actual pass refuses this inconsistent discovery configuration before
	// connecting. Its error is the control input to the propagation property;
	// expected Host success/failure never comes from observing the Host.
	passErr := f.api.agentLoop.ReconcileMCP(context.Background())
	require.Error(t, passErr, "R1a instrument: the real configured pass must fail, not merely a server connection")
	err := f.host.ReconcileMCP()
	require.Error(t, err, "R1a: a failed pass must not become Host success")
	assert.ErrorContains(t, err, passErr.Error(), "R1a: wrapping is allowed but the underlying pass failure must be preserved")

	cfg.Tools.MCP.Enabled = false
	cfg.Tools.MCP.Discovery.Enabled = false
	cfg.Tools.MCP.Servers = nil
	require.NoError(t, f.host.ReconcileMCP(), "R1a positive control: a valid empty pass is not permanently failed")
}

// oracle: lead-approved S2D R1b / packageMCPReconcileTimeout contract:
// the Host bounds a pass to 20 seconds. At 13086806c the duration is a const
// and the concrete AgentLoop call has no injectable pass or short clock.
// This row is deliberately loud, not a wall-clock guess or skipped test.
func TestB6HostS2DR1bDeadlineNeedsExistingClockSeam(t *testing.T) {
	t.Log("oracle: lead-approved S2D R1b: waiting pass must receive a bounded context and return its deadline error")
	t.Fatal("BLOCKED: deterministic short-clock/pass injection for Host.ReconcileMCP not implemented at 13086806c — required by lead-approved S2D R1b 20-second contract; BE1 seam needed")
}

package omnpkg_test

// b4_connector_plan_test.go — B4T-04 and B4T-05: final-name allocation
// (B4C-12), the one-write batch and its E1–E3 outcomes (B4C-14), ownership
// and undo with the credential clean-up (B4C-18, B4C-28, B4C-29), Present
// and the person-undo guard.

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func planConnectors(t *testing.T, h omnpkg.Host, recs ...omnpkg.ConnectorRecord) (omnpkg.KindPlan, memPayload, error) {
	t.Helper()
	p := memPayload{}
	els := make([]omnpkg.ManifestElement, 0, len(recs))
	for _, r := range recs {
		els = append(els, connectorElement(t, p, r))
	}
	kp, err := connectorKindUnderTest(t).Plan(context.Background(), h, els, p, true)
	return kp, p, err
}

func TestB4ConnectorPlanAllocation(t *testing.T) {
	h := newCredHost(t)
	h.Config.Tools.MCP.Servers["GitHub"] = config.MCPServerConfig{Command: "x"}
	h.Config.Tools.MCP.Servers["other"] = config.MCPServerConfig{Command: "x", EnvRefs: map[string]string{"K": "mcp_fetch_K"}}
	h.Credentials = []string{"mcp_search_TOKEN"}

	kp, _, err := planConnectors(t, h,
		stdioRecord("github", "GITHUB_TOKEN"), // name taken, case ignored
		stdioRecord("fetch", "K"),             // derived ref used by another server
		stdioRecord("search", "TOKEN"),        // derived ref is a stored credential
		stdioRecord("free", "A"),
	)
	require.NoError(t, err)
	final := map[string]string{}
	for _, it := range kp.Items {
		final[it.Ref] = it.Target
		require.Equal(t, omnpkg.ItemActionAdd, it.Action)
		require.Equal(t, omnpkg.ItemStatePlanned, it.State)
		require.Equal(t, omnpkg.PhaseBeforeAgents, it.Phase)
		require.NotEmpty(t, it.Fingerprint)
	}
	ref := func(n string) string { return "connector:" + omnpkg.ConnectorSourceID(n) }
	require.Equal(t, "github-imported", final[ref("github")])
	require.Equal(t, "fetch-imported", final[ref("fetch")])
	require.Equal(t, "search-imported", final[ref("search")])
	require.Equal(t, "free", final[ref("free")])
	require.Equal(t, map[string]string{"github": "github-imported", "fetch": "fetch-imported", "search": "search-imported", "free": "free"}, kp.Renames.Connectors)

	for _, it := range kp.Items {
		if it.Ref == ref("free") {
			require.Equal(t, []string{"cred:mcp_free_A"}, it.Pending, "import-owned derived names, journaled at plan time")
		}
	}
	renamed := make([]string, 0, len(kp.Warnings))
	for _, w := range kp.Warnings {
		require.Equal(t, omnpkg.WarnConnectorRenamed, w.Code)
		renamed = append(renamed, w.Items[0])
	}
	require.ElementsMatch(t, []string{"github", "fetch", "search"}, renamed)
	for _, r := range kp.Rows {
		require.Equal(t, []string{"Added switched off."}, r.Details)
		require.Equal(t, r.ProposedName != r.Name, r.Renamed)
	}
	require.Empty(t, h.Checkpoints, "Plan writes nothing")
	require.Zero(t, h.ConfigUpdates)
}

func TestB4ConnectorPlanSuffixExhausted(t *testing.T) {
	h := newCredHost(t)
	h.Config.Tools.MCP.Servers["s"] = config.MCPServerConfig{Command: "x"}
	h.Config.Tools.MCP.Servers["s-imported"] = config.MCPServerConfig{Command: "x"}
	for i := 2; i <= 99; i++ {
		h.Config.Tools.MCP.Servers["s-imported-"+strconv.Itoa(i)] = config.MCPServerConfig{Command: "x"}
	}
	_, _, err := planConnectors(t, h, stdioRecord("s"))
	require.Equal(t, omnpkg.CodeNameSuffixExhausted, omnpkg.CodeOf(err))
	delete(h.Config.Tools.MCP.Servers, "s-imported-99")
	kp, _, err := planConnectors(t, h, stdioRecord("s"))
	require.NoError(t, err)
	require.Equal(t, "s-imported-99", kp.Items[0].Target)
}

func TestB4ConnectorPlanSameBundleTwice(t *testing.T) {
	// Two bundle connectors whose names differ only in case compete for one
	// name: the second gets the suffix.
	h := newCredHost(t)
	kp, _, err := planConnectors(t, h, stdioRecord("svc"), stdioRecord("SVC"))
	require.NoError(t, err)
	got := []string{kp.Items[0].Target, kp.Items[1].Target}
	require.ElementsMatch(t, []string{"SVC", "svc-imported"}, got)
}

func TestB4ConnectorPlanCredentialNamesFail(t *testing.T) {
	h := &failingCredNames{credHost: newCredHost(t)}
	_, _, err := planConnectors(t, h, stdioRecord("a"))
	require.Error(t, err)
}

type failingCredNames struct{ *credHost }

func (failingCredNames) CredentialNames() ([]string, error) { return nil, errors.New("store locked") }

// planAndWrite plans recs and runs the one batch write.
func planAndWrite(t *testing.T, h *credHost, recs ...omnpkg.ConnectorRecord) ([]*omnpkg.JournalItem, error) {
	t.Helper()
	kp, p, err := planConnectors(t, h, recs...)
	require.NoError(t, err)
	items := make([]*omnpkg.JournalItem, len(kp.Items))
	for i := range kp.Items {
		items[i] = &kp.Items[i]
	}
	bw, ok := connectorKindUnderTest(t).(omnpkg.BatchWriter)
	require.True(t, ok, "the connector kind writes its phase in one batch")
	return items, bw.WriteBatch(context.Background(), h, items, p)
}

func TestB4ConnectorWriteDone(t *testing.T) {
	h := newCredHost(t)
	h.Config.Tools.MCP.Servers["keep"] = config.MCPServerConfig{Enabled: true, Command: "y"}
	h.Config.Tools.MCP.Enabled = true
	items, err := planAndWrite(t, h, stdioRecord("a", "K"), stdioRecord("b"))
	require.NoError(t, err)
	require.Equal(t, 1, h.ConfigUpdates, "one config write for the whole phase")
	for _, it := range items {
		require.Equal(t, omnpkg.ItemStateWritten, it.State)
		entry := h.Config.Tools.MCP.Servers[it.Target]
		require.False(t, entry.Enabled, "imported servers are switched off")
		require.Equal(t, fingerprint(t, it.Target, entry), it.WrittenFingerprint)
	}
	require.Equal(t, map[string]string{"K": "mcp_a_K"}, h.Config.Tools.MCP.Servers["a"].EnvRefs)
	require.True(t, h.Config.Tools.MCP.Servers["keep"].Enabled, "another server's entry is untouched")
	require.True(t, h.Config.Tools.MCP.Enabled, "the global switch is untouched")
	// applying is checkpointed before the write, written after it
	var states []string
	for _, c := range h.Checkpoints {
		if c.Ref == items[0].Ref {
			states = append(states, c.State)
		}
	}
	require.Equal(t, []string{omnpkg.ItemStateApplying, omnpkg.ItemStateWritten}, states)
}

func TestB4ConnectorWriteOutcomes(t *testing.T) {
	t.Run("none: refused", func(t *testing.T) {
		h := newCredHost(t)
		h.ConfigPersistence = omnpkg.PersistenceNone
		items, err := planAndWrite(t, h, stdioRecord("a"))
		require.Error(t, err)
		require.Equal(t, omnpkg.ItemStateRefused, items[0].State)
		require.Equal(t, omnpkg.ItemStateRefused, lastCheckpoint(t, h.fakeHost, items[0].Ref).State)
		require.Empty(t, items[0].WrittenFingerprint)
	})
	t.Run("unknown: stays applying", func(t *testing.T) {
		h := newCredHost(t)
		h.ConfigPersistence = omnpkg.PersistenceUnknown
		items, err := planAndWrite(t, h, stdioRecord("a"))
		require.Error(t, err)
		require.Equal(t, omnpkg.ItemStateApplying, items[0].State)
		require.Equal(t, omnpkg.ItemStateApplying, lastCheckpoint(t, h.fakeHost, items[0].Ref).State)
	})
	t.Run("name taken since the plan: nothing written", func(t *testing.T) {
		h := newCredHost(t)
		kp, p, err := planConnectors(t, h, stdioRecord("a"), stdioRecord("b"))
		require.NoError(t, err)
		h.Config.Tools.MCP.Servers["B"] = config.MCPServerConfig{Command: "someone"}
		items := []*omnpkg.JournalItem{&kp.Items[0], &kp.Items[1]}
		bw, ok := connectorKindUnderTest(t).(omnpkg.BatchWriter)
		require.True(t, ok)
		err = bw.WriteBatch(context.Background(), h, items, p)
		require.Equal(t, omnpkg.CodeTargetChanged, omnpkg.CodeOf(err))
		_, wrote := h.Config.Tools.MCP.Servers["a"]
		require.False(t, wrote, "the closure refuses before it writes anything")
		for _, it := range items {
			require.Equal(t, omnpkg.ItemStateRefused, it.State)
		}
	})
	t.Run("derived ref stored since the plan", func(t *testing.T) {
		h := newCredHost(t)
		kp, p, err := planConnectors(t, h, stdioRecord("a", "K"))
		require.NoError(t, err)
		h.Credentials = []string{"mcp_a_K"}
		err = connectorKindUnderTest(t).Write(context.Background(), h, &kp.Items[0], p)
		require.Equal(t, omnpkg.CodeTargetChanged, omnpkg.CodeOf(err))
		require.Equal(t, omnpkg.ItemStateRefused, kp.Items[0].State)
	})
}

func TestB4ConnectorUndoAdd(t *testing.T) {
	k := connectorKindUnderTest(t)
	t.Run("written: removed, reconciled, owned names deleted", func(t *testing.T) {
		h := newCredHost(t)
		items, err := planAndWrite(t, h, stdioRecord("a", "K", "USED"))
		require.NoError(t, err)
		h.InUse["mcp_a_USED"] = true
		it := *items[0]
		h.Config.Tools.MCP.Servers["a"] = config.MCPServerConfig{Enabled: true, Command: "edited"} // edited since: still removed (CA ruling 1)
		require.NoError(t, k.Undo(context.Background(), h, it))
		_, still := h.Config.Tools.MCP.Servers["a"]
		require.False(t, still)
		require.Equal(t, 1, h.ReconcileCalls)
		require.Equal(t, []string{"mcp_a_K"}, h.DeletedCredentials, "a name still in use is not deleted")
		last := lastCheckpoint(t, h.fakeHost, it.Ref)
		require.Equal(t, omnpkg.ItemStateUndone, last.State)
		require.Empty(t, last.Pending)
		// idempotent: a second run (state written again, as after a crash) is harmless
		require.NoError(t, k.Undo(context.Background(), h, it))
	})
	t.Run("use check unavailable: name kept, not undone", func(t *testing.T) {
		h := newCredHost(t)
		items, err := planAndWrite(t, h, stdioRecord("a", "K"))
		require.NoError(t, err)
		// Since G1 (88005b5ce, CA ruling 51) every Host has CredentialInUse;
		// "unavailable" is now the gateway stub's answer, not_built.
		h.InUseErr = &omnpkg.PackageError{Code: omnpkg.CodeNotBuilt}
		err = k.Undo(context.Background(), h, *items[0])
		require.Error(t, err)
		require.Contains(t, err.Error(), "connector_key:a/K")
		require.Empty(t, h.DeletedCredentials)
		last := lastCheckpoint(t, h.fakeHost, items[0].Ref)
		require.NotEqual(t, omnpkg.ItemStateUndone, last.State)
		require.Equal(t, []string{"cred:mcp_a_K"}, last.Pending)
	})
	t.Run("use check fails: name kept", func(t *testing.T) {
		h := newCredHost(t)
		items, err := planAndWrite(t, h, stdioRecord("a", "K"))
		require.NoError(t, err)
		h.InUseErr = errors.New("enumeration failed")
		err = k.Undo(context.Background(), h, *items[0])
		require.ErrorIs(t, err, h.InUseErr, "the check's own error reaches the caller")
		require.Contains(t, err.Error(), "connector_key:a/K")
		require.Empty(t, h.DeletedCredentials)
	})
	t.Run("delete fails: name kept, cause returned", func(t *testing.T) {
		h := newCredHost(t)
		items, err := planAndWrite(t, h, stdioRecord("a", "K"))
		require.NoError(t, err)
		h.DeleteErr = errors.New("store locked")
		err = k.Undo(context.Background(), h, *items[0])
		require.ErrorIs(t, err, h.DeleteErr)
		require.Contains(t, err.Error(), "connector_key:a/K")
		last := lastCheckpoint(t, h.fakeHost, items[0].Ref)
		require.NotEqual(t, omnpkg.ItemStateUndone, last.State)
		require.Equal(t, []string{"cred:mcp_a_K"}, last.Pending)
	})
	t.Run("applying: kept and listed, nothing removed", func(t *testing.T) {
		h := newCredHost(t)
		h.ConfigPersistence = omnpkg.PersistenceUnknown
		items, _ := planAndWrite(t, h, stdioRecord("a", "K"))
		h.Config.Tools.MCP.Servers["a"] = config.MCPServerConfig{Command: "x"}
		require.NoError(t, k.Undo(context.Background(), h, *items[0]))
		_, still := h.Config.Tools.MCP.Servers["a"]
		require.True(t, still, "an applying item is not provable and is kept (L-O)")
		last := lastCheckpoint(t, h.fakeHost, items[0].Ref)
		require.Equal(t, omnpkg.ItemStateKept, last.State)
		require.Equal(t, omnpkg.UndoKeptUnverifiedItem, last.KeptReason)
		require.Empty(t, h.DeletedCredentials)
		require.Zero(t, h.ReconcileCalls)
	})
	for _, st := range []string{omnpkg.ItemStatePlanned, omnpkg.ItemStateRefused, omnpkg.ItemStateUnchanged, omnpkg.ItemStateUndone} {
		t.Run("not owned: "+st, func(t *testing.T) {
			h := newCredHost(t)
			h.Config.Tools.MCP.Servers["a"] = config.MCPServerConfig{Command: "someone else"}
			it := omnpkg.JournalItem{Ref: "connector:x", Kind: "connector", Target: "a", Action: omnpkg.ItemActionAdd, State: st, Pending: []string{"cred:mcp_a_K"}}
			require.NoError(t, k.Undo(context.Background(), h, it))
			_, still := h.Config.Tools.MCP.Servers["a"]
			require.True(t, still)
			require.Empty(t, h.DeletedCredentials)
			require.Zero(t, h.ConfigUpdates)
		})
	}
}

func TestB4ConnectorUndoPersonGuard(t *testing.T) {
	k := connectorKindUnderTest(t)
	setup := func(t *testing.T) (*credHost, omnpkg.JournalItem, *map[string]string) {
		h := newCredHost(t)
		items, err := planAndWrite(t, h, stdioRecord("a"))
		require.NoError(t, err)
		it := *items[0]
		marked := map[string]string{}
		h.RunCtx.Guard = &omnpkg.UndoGuard{
			Approved: omnpkg.UndoParts{"mcp:a": it.WrittenFingerprint},
			Mark: func(ends map[string]string) error {
				for p, e := range ends {
					marked[p] = e
				}
				return nil
			},
		}
		return h, it, &marked
	}
	t.Run("unchanged: marked absent then removed", func(t *testing.T) {
		h, it, marked := setup(t)
		require.NoError(t, k.Undo(context.Background(), h, it))
		require.Equal(t, map[string]string{"mcp:a": omnpkg.UndoEndAbsent}, *marked)
		_, still := h.Config.Tools.MCP.Servers["a"]
		require.False(t, still)
	})
	t.Run("edited after the decision: kept, nothing marked", func(t *testing.T) {
		h, it, marked := setup(t)
		e := h.Config.Tools.MCP.Servers["a"]
		e.Enabled = true
		h.Config.Tools.MCP.Servers["a"] = e
		err := k.Undo(context.Background(), h, it)
		require.ErrorIs(t, err, omnpkg.ErrChangedSinceApproval)
		require.Empty(t, *marked)
		require.True(t, h.Config.Tools.MCP.Servers["a"].Enabled)
	})
	t.Run("failed mark: nothing removed", func(t *testing.T) {
		h, it, _ := setup(t)
		h.RunCtx.Guard.Mark = func(map[string]string) error { return errors.New("disk full") }
		require.Error(t, k.Undo(context.Background(), h, it))
		_, still := h.Config.Tools.MCP.Servers["a"]
		require.True(t, still)
	})
	t.Run("resumed after the removal: own progress", func(t *testing.T) {
		h, it, _ := setup(t)
		h.RunCtx.Guard.Marks = omnpkg.UndoMarks{"mcp:a": {omnpkg.UndoEndAbsent}}
		delete(h.Config.Tools.MCP.Servers, "a")
		require.NoError(t, k.Undo(context.Background(), h, it))
		require.Equal(t, omnpkg.ItemStateUndone, lastCheckpoint(t, h.fakeHost, it.Ref).State)
	})
}

func TestB4ConnectorPresentAndChanged(t *testing.T) {
	k := connectorKindUnderTest(t)
	h := newCredHost(t)
	items, err := planAndWrite(t, h, stdioRecord("a"))
	require.NoError(t, err)
	it := *items[0]
	ok, err := k.Present(context.Background(), h, it)
	require.NoError(t, err)
	require.True(t, ok)
	for _, st := range []string{omnpkg.ItemStatePlanned, omnpkg.ItemStateApplying, omnpkg.ItemStateRefused, omnpkg.ItemStateUndone} {
		c := it
		c.State = st
		ok, err = k.Present(context.Background(), h, c)
		require.NoError(t, err)
		require.False(t, ok, st)
	}

	cc, isChecker := k.(omnpkg.ChangeChecker)
	require.True(t, isChecker)
	changed, _, parts, err := cc.Changed(context.Background(), h, it)
	require.NoError(t, err)
	require.False(t, changed)
	require.Equal(t, omnpkg.UndoParts{"mcp:a": it.WrittenFingerprint}, parts)

	e := h.Config.Tools.MCP.Servers["a"]
	e.Args = []string{"--edited"}
	h.Config.Tools.MCP.Servers["a"] = e
	changed, reason, _, err := cc.Changed(context.Background(), h, it)
	require.NoError(t, err)
	require.True(t, changed)
	require.NotEmpty(t, reason)

	delete(h.Config.Tools.MCP.Servers, "a")
	changed, _, parts, err = cc.Changed(context.Background(), h, it)
	require.NoError(t, err)
	require.True(t, changed)
	require.Empty(t, parts)
	ok, err = k.Present(context.Background(), h, it)
	require.NoError(t, err)
	require.False(t, ok)
}

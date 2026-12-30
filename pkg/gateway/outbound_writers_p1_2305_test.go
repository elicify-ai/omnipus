package gateway

import (
	"net/http"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/require"
)

const p12305Outbound = "set_channel_outbound"

// §1 / §6: explicit Allow is an ordinary stored setting. Neither an HTTP
// success with no write, nor a runtime floor over a stored Ask, is sufficient.
func TestP12305OutboundRESTWritersPersistAllow(t *testing.T) {
	t.Run("global", func(t *testing.T) {
		f := q7PolicyFixture(t)
		q7RequirePermissionsRoute(t, f.wu6Fixture)
		require.Equal(t, "ask", q7StoredGlobalPolicy(t, f.wu6Fixture, p12305Outbound), "instrument: Allow is a change")
		rec := q7PatchPermissions(t, f.wu6Fixture, `{"policies":{"set_channel_outbound":"allow"}}`)
		require.Equal(t, http.StatusOK, rec.Code, "global writer must accept Allow: %s", rec.Body.String())
		require.Equal(t, "allow", q7StoredGlobalPolicy(t, f.wu6Fixture, p12305Outbound), "fresh config.json read must show Allow")
	})
	for _, endpoint := range []string{"tools", "tools_roundtrip", "agent_sparse", "agent_tools_cfg"} {
		for _, id := range []string{"mia", "omnipus"} {
			t.Run(endpoint+"_"+id, func(t *testing.T) {
				f := q7PolicyFixture(t)
				before, err := agentstore.New(f.f1277.home).ReadState(id)
				require.NoError(t, err)
				if before.Agent.Tools != nil {
					require.NotEqual(t, config.ToolPolicyAllow, before.Agent.Tools.Builtin.Policies[p12305Outbound], "instrument: Allow was not already stored")
				}
				url, payload := q7PolicyPayload(t, f.wu6Fixture, endpoint, id, "allow", false)
				rec := t14Request(t, f.wu6Fixture, http.MethodPut, url, payload, true)
				require.Equal(t, http.StatusOK, rec.Code, "per-agent Allow must be accepted: %s", rec.Body.String())
				p12305ReadStoredOutboundAllow(t, f.f1277.home, id)
			})
		}
	}
	for _, form := range []string{"sparse", "complete"} {
		t.Run("create_"+form, func(t *testing.T) {
			f := q7PolicyFixture(t)
			f.mux.Handle("/api/v1/agents", f.api.withAuth(f.api.HandleAgents))
			body := map[string]any{"type": "Main", "name": "Outbound policy fixture", "soul": "Test colleague."}
			if form == "sparse" {
				body["tool_policy_changes"] = map[string]any{"set": map[string]string{p12305Outbound: "allow"}}
			} else {
				full := fullBuiltinPolicyMap("deny")
				delete(full, "Skill") // Infrastructure tool has no per-agent permission (C-21).
				full[p12305Outbound] = "allow"
				body["tools_cfg"] = map[string]any{"builtin": map[string]any{"policies": full}}
			}
			rec := t14Request(t, f.wu6Fixture, http.MethodPost, "/api/v1/agents", string(b8JSON(t, body)), true)
			require.Equal(t, http.StatusCreated, rec.Code, "REST create must accept Allow: %s", rec.Body.String())
			id := decodeAgentResp(t, rec.Body.Bytes()).Id
			require.NotEmpty(t, id)
			p12305ReadStoredOutboundAllow(t, f.f1277.home, id)
		})
	}
}

func p12305ReadStoredOutboundAllow(t *testing.T, home, id string) {
	t.Helper()
	state, err := agentstore.New(home).ReadState(id)
	require.NoError(t, err)
	require.NotNil(t, state.Agent.Tools)
	require.Equal(t, config.ToolPolicyAllow, state.Agent.Tools.Builtin.Policies[p12305Outbound], "fresh entity read must carry literal Allow")
}

func TestP12305OutboundPackageImportPersistsAllow(t *testing.T) {
	for _, mode := range []string{"new", "replace"} {
		t.Run(mode, func(t *testing.T) {
			b8RequireAgentKind(t)
			f := newB8GatewayFixture(t, mode == "replace")
			cfg := f.api.agentLoop.GetConfig()
			cfg.Sandbox.ToolPolicies[p12305Outbound] = "allow" // A carried Allow cannot loosen the ceiling.
			record := mainRecord(specSourceID, "Writer", "Outbound import test")
			record["tools"] = map[string]any{"builtin": map[string]any{"policies": map[string]string{p12305Outbound: "allow"}}}
			b8UploadBundle(t, f, b8AgentRecordBundle(t, record))
			preview, row := b8AgentRow(t, b8Replan(t, f, f.first, mode, nil))
			id, action := b8LiveAgentID, "replace"
			if mode == "new" {
				action = "add"
			} else {
				require.NotNil(t, row.TargetId)
				require.Equal(t, id, *row.TargetId, "instrument: real preview resolves the seeded target")
				before, err := agentstore.New(f.api.homePath).ReadState(id)
				require.NoError(t, err)
				if before.Agent.Tools != nil {
					require.NotEqual(t, config.ToolPolicyAllow, before.Agent.Tools.Builtin.Policies[p12305Outbound], "instrument: target did not already store Allow")
				}
			}
			require.Equal(t, specSourceID, row.SourceId)
			require.Equal(t, action, string(row.Action), "instrument: import uses the intended agent write")
			got := b8Apply(t, f, f.first, mode, preview.PlanDigest, nil)
			require.Equal(t, http.StatusOK, got.Code, "import accepts outbound Allow: %s", got.Body)
			if mode == "new" {
				created := decodeApplyResult(t, got).Created
				require.Len(t, created, 1)
				require.Equal(t, specSourceID, created[0].SourceId)
				id = created[0].NewId
				require.NotEmpty(t, id)
				require.NotEqual(t, specSourceID, id)
			}
			p12305ReadStoredOutboundAllow(t, f.api.homePath, id)
		})
	}
}

func TestP12305OutboundAskRunsUnderAuto(t *testing.T) {
	t.Run("auto", func(t *testing.T) { p12305DiscordOutboundSave(t, false) })
	t.Run("auto_and_active_god_mode", func(t *testing.T) { p12305DiscordOutboundSave(t, true) })
}

func p12305DiscordOutboundSave(t *testing.T, god bool) {
	t.Helper()
	f := q7Fixture(t, "discord", "discord", "jim")
	var sid string
	if god {
		// cq2Caller asserts an effective Ask, which active God Mode now lifts.
		sid = q7FollowupCaller(t, f, "mia", true, true)
	} else {
		sid = cq2Caller(t, f, "mia", false, true)
	}
	require.NoError(t, f.al.MutateConfig(func(cfg *config.Config) error {
		inst := cfg.Channels["discord"]
		inst.Enabled = true
		cfg.Channels["discord"] = inst
		return cfgfile.Save(f.f1277.configPath, cfg)
	}))
	adapter := cq2DiscordEdge(f, true, "")
	before := t14Read(t, f, "discord")
	const callID = "p1-outbound-auto"
	args := q7Args("discord", "agent_may_start", before.Revision, []string{"222"})
	events := cq2Start(t, f, sid, "mia", callID, args)
	cq2NoCard(t, f, events, sid, callID) // Drains a wrongly-created card with No, and checks audit independently.
	t13AssertOutbound(t, f, "discord", "agent_may_start", []string{"discord:222"})
	require.NotEqual(t, before.Revision, t14Read(t, f, "discord").Revision, "the already-completed turn actually saved a change")
	require.Equal(t, []string{"discord:222"}, adapter.lookupSnapshot(), "one lookup at the connector I/O edge")
}

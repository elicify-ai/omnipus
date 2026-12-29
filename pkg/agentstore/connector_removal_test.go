// connector_removal_test.go: removing a server strips its bindings and its
// per-agent permission keys from every agent record, and a failed commit
// restores the records, so a failed save removes nothing.

package agentstore

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
)

func removalAgent(name string, servers []config.AgentMCPServerBinding, policies map[string]config.ToolPolicy) *config.AgentConfig {
	return &config.AgentConfig{
		Name: name,
		Tools: &config.AgentToolsCfg{
			Builtin: config.AgentBuiltinToolsCfg{Policies: policies},
			MCP:     config.AgentMCPToolsCfg{Servers: servers},
		},
	}
}

func mustCreate(t *testing.T, s *Store, id string, cfg *config.AgentConfig) {
	t.Helper()
	if err := s.Create(id, cfg); err != nil {
		t.Fatalf("Create %q: %v", id, err)
	}
}

func recordRaw(t *testing.T, s *Store, id string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.Dir(), id+".json"))
	if err != nil {
		t.Fatalf("read raw record %q: %v", id, err)
	}
	return raw
}

func bindingsOf(t *testing.T, s *Store, id string) []config.AgentMCPServerBinding {
	t.Helper()
	rec, err := s.Get(id)
	if err != nil {
		t.Fatalf("Get %q: %v", id, err)
	}
	if rec.Tools == nil {
		return nil
	}
	return rec.Tools.MCP.Servers
}

func policiesOf(t *testing.T, s *Store, id string) map[string]config.ToolPolicy {
	t.Helper()
	rec, err := s.Get(id)
	if err != nil {
		t.Fatalf("Get %q: %v", id, err)
	}
	if rec.Tools == nil {
		return nil
	}
	return rec.Tools.Builtin.Policies
}

// TestRemoveConnector_StripsBoundAgentOnly: the bound agent loses the
// binding and its permission keys for the server; the agent bound to another
// server is untouched.
func TestRemoveConnector_StripsBoundAgentOnly(t *testing.T) {
	s := newTestStore(t)
	mustCreate(t, s, "agent-a", removalAgent("A",
		[]config.AgentMCPServerBinding{{ID: "mail"}},
		map[string]config.ToolPolicy{"mcp_mail_*": config.ToolPolicyAsk, "mcp_mail_list": config.ToolPolicyDeny}))
	mustCreate(t, s, "agent-b", removalAgent("B",
		[]config.AgentMCPServerBinding{{ID: "chat"}},
		map[string]config.ToolPolicy{"mcp_chat_*": config.ToolPolicyDeny}))
	rawB := recordRaw(t, s, "agent-b")

	changed, err := s.RemoveConnector("mail", []string{"chat"}, func() error { return nil })
	if err != nil {
		t.Fatalf("RemoveConnector: %v", err)
	}
	if !reflect.DeepEqual(changed, []string{"agent-a"}) {
		t.Fatalf("changed = %v, want [agent-a]", changed)
	}
	if got := bindingsOf(t, s, "agent-a"); len(got) != 0 {
		t.Fatalf("agent-a bindings after removal = %v, want none", got)
	}
	if got := policiesOf(t, s, "agent-a"); len(got) != 0 {
		t.Fatalf("agent-a policies after removal = %v, want none", got)
	}
	if raw := string(recordRaw(t, s, "agent-a")); strings.Contains(raw, "mail") {
		t.Fatalf("agent-a record still mentions the removed server:\n%s", raw)
	}
	if got := bindingsOf(t, s, "agent-b"); len(got) != 1 || got[0].ID != "chat" {
		t.Fatalf("agent-b bindings = %v, want [chat]", got)
	}
	if got := policiesOf(t, s, "agent-b"); !reflect.DeepEqual(got, map[string]config.ToolPolicy{"mcp_chat_*": config.ToolPolicyDeny}) {
		t.Fatalf("agent-b policies = %v, want unchanged", got)
	}
	if !reflect.DeepEqual(recordRaw(t, s, "agent-b"), rawB) {
		t.Fatal("agent-b record bytes changed although it never held the server")
	}
}

// TestRemoveConnector_KeepsSimilarNames: a record bound to mail and mail2
// keeps the mail2 binding and the keys of mail2 and mail_archive; the mail
// binding and mail's own keys go. mail_archive gets its own entry for what
// mail's wildcard decided for it.
func TestRemoveConnector_KeepsSimilarNames(t *testing.T) {
	s := newTestStore(t)
	mustCreate(t, s, "agent-c", removalAgent("C",
		[]config.AgentMCPServerBinding{{ID: "mail"}, {ID: "mail2"}},
		map[string]config.ToolPolicy{
			"mcp_mail_*":            config.ToolPolicyAsk,
			"mcp_mail_list":         config.ToolPolicyAsk,
			"mcp_mail2_*":           config.ToolPolicyDeny,
			"mcp_mail_archive_list": config.ToolPolicyAllow,
		}))

	if _, err := s.RemoveConnector("mail", []string{"mail2", "mail_archive"}, func() error { return nil }); err != nil {
		t.Fatalf("RemoveConnector: %v", err)
	}
	gotBindings := bindingsOf(t, s, "agent-c")
	if len(gotBindings) != 1 || gotBindings[0].ID != "mail2" {
		t.Fatalf("agent-c bindings = %v, want [mail2]", gotBindings)
	}
	gotPolicies := policiesOf(t, s, "agent-c")
	want := map[string]config.ToolPolicy{
		"mcp_mail_archive_*":    config.ToolPolicyAsk,
		"mcp_mail2_*":           config.ToolPolicyDeny,
		"mcp_mail_archive_list": config.ToolPolicyAllow,
	}
	if !reflect.DeepEqual(gotPolicies, want) {
		t.Fatalf("agent-c policies = %v, want %v", gotPolicies, want)
	}
}

// TestRemoveConnector_RestoresRecordsWhenCommitFails: when the config save
// fails, every stripped record is restored, so a failed save removes nothing.
func TestRemoveConnector_RestoresRecordsWhenCommitFails(t *testing.T) {
	s := newTestStore(t)
	mustCreate(t, s, "agent-a", removalAgent("A",
		[]config.AgentMCPServerBinding{{ID: "mail"}},
		map[string]config.ToolPolicy{"mcp_mail_*": config.ToolPolicyAsk}))
	rawA := recordRaw(t, s, "agent-a")

	commitErr := errors.New("disk full")
	_, err := s.RemoveConnector("mail", nil, func() error { return commitErr })
	if !errors.Is(err, commitErr) {
		t.Fatalf("RemoveConnector error = %v, want it to wrap the commit failure", err)
	}
	if got := bindingsOf(t, s, "agent-a"); len(got) != 1 || got[0].ID != "mail" {
		t.Fatalf("agent-a bindings after failed save = %v, want [mail]", got)
	}
	if got := policiesOf(t, s, "agent-a"); !reflect.DeepEqual(got, map[string]config.ToolPolicy{"mcp_mail_*": config.ToolPolicyAsk}) {
		t.Fatalf("agent-a policies after failed save = %v, want restored", got)
	}
	if !reflect.DeepEqual(recordRaw(t, s, "agent-a"), rawA) {
		t.Fatal("agent-a record bytes differ after the rollback")
	}
}

// TestRemoveConnector_NoBindingNoChange: records that never held the server
// are not rewritten, and nothing is reported changed.
func TestRemoveConnector_NoBindingNoChange(t *testing.T) {
	s := newTestStore(t)
	mustCreate(t, s, "agent-d", removalAgent("D", nil, nil))
	rawD := recordRaw(t, s, "agent-d")

	changed, err := s.RemoveConnector("mail", nil, func() error { return nil })
	if err != nil {
		t.Fatalf("RemoveConnector: %v", err)
	}
	if len(changed) != 0 {
		t.Fatalf("changed = %v, want none", changed)
	}
	if !reflect.DeepEqual(recordRaw(t, s, "agent-d"), rawD) {
		t.Fatal("a record without the server was rewritten")
	}
}

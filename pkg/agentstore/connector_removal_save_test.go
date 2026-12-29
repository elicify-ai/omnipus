// connector_removal_save_test.go: what RemoveMCPServers does around the
// config.json save: put back, kept after a committed save, refused when a
// record cannot be read.

package agentstore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

func writeServers(t *testing.T, s *Store, names ...string) string {
	t.Helper()
	path := filepath.Join(s.home, "config.json")
	entries := make([]string, 0, len(names))
	for _, name := range names {
		entries = append(entries, `"`+name+`":{"command":"x"}`)
	}
	doc := `{"tools":{"mcp":{"servers":{` + strings.Join(entries, ",") + `}}}}`
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func seedMailAgent(t *testing.T, s *Store) {
	t.Helper()
	mustCreate(t, s, "agent-a", removalAgent("A",
		[]config.AgentMCPServerBinding{{ID: "mail"}, {ID: "chat"}},
		map[string]config.ToolPolicy{"mcp_mail_*": config.ToolPolicyAsk, "mcp_chat_*": config.ToolPolicyDeny}))
}

// TestRemoveMCPServers_SeveralAtOnce: two servers leave in one save; the
// third keeps its assignment, and each changed agent is named once.
func TestRemoveMCPServers_SeveralAtOnce(t *testing.T) {
	s := newTestStore(t)
	path := writeServers(t, s, "mail", "chat", "notes")
	mustCreate(t, s, "agent-a", removalAgent("A",
		[]config.AgentMCPServerBinding{{ID: "mail"}, {ID: "chat"}, {ID: "notes"}}, nil))
	saves := 0
	agents, err := RemoveMCPServers(s.home, path, []string{"mail", "chat", "absent"}, func() error { saves++; return nil })
	if err != nil {
		t.Fatalf("RemoveMCPServers: %v", err)
	}
	if saves != 1 || !reflect.DeepEqual(agents, []string{"agent-a"}) {
		t.Fatalf("saves = %d, agents = %v, want one save and [agent-a]", saves, agents)
	}
	if got := bindingsOf(t, s, "agent-a"); len(got) != 1 || got[0].ID != "notes" {
		t.Fatalf("bindings = %v, want [notes]", got)
	}
}

// TestRemoveMCPServers_FailedSavePutsBackAll: a failed save of a removal of
// two servers leaves the record byte for byte as it was.
func TestRemoveMCPServers_FailedSavePutsBackAll(t *testing.T) {
	s := newTestStore(t)
	path := writeServers(t, s, "mail", "chat")
	seedMailAgent(t, s)
	before := recordRaw(t, s, "agent-a")
	saveErr := errors.New("disk full")
	agents, err := RemoveMCPServers(s.home, path, []string{"mail", "chat"}, func() error { return saveErr })
	if !errors.Is(err, saveErr) || len(agents) != 0 {
		t.Fatalf("agents = %v, err = %v, want none and the save error", agents, err)
	}
	if got := recordRaw(t, s, "agent-a"); !reflect.DeepEqual(got, before) {
		t.Fatalf("record after the failed save:\n%s\nwant:\n%s", got, before)
	}
}

// TestRemoveMCPServers_CommittedSaveErrorKeepsRemoval: the save took the
// server out of config.json and then failed; the assignment must not come
// back for a server that is gone.
func TestRemoveMCPServers_CommittedSaveErrorKeepsRemoval(t *testing.T) {
	s := newTestStore(t)
	path := writeServers(t, s, "mail", "chat")
	seedMailAgent(t, s)
	refreshErr := errors.New("refresh failed")
	agents, err := RemoveMCPServers(s.home, path, []string{"mail"}, func() error {
		writeServers(t, s, "chat")
		return refreshErr
	})
	if !errors.Is(err, refreshErr) || !reflect.DeepEqual(agents, []string{"agent-a"}) {
		t.Fatalf("agents = %v, err = %v, want [agent-a] and the refresh error", agents, err)
	}
	if got := bindingsOf(t, s, "agent-a"); len(got) != 1 || got[0].ID != "chat" {
		t.Fatalf("bindings = %v, want [chat]", got)
	}
}

// TestRemoveConnector_PutBackKeepsOtherChange: a change someone else saved
// to the record between the removal and the failed save survives.
func TestRemoveConnector_PutBackKeepsOtherChange(t *testing.T) {
	s := newTestStore(t)
	seedMailAgent(t, s)
	saveErr := errors.New("disk full")
	_, err := s.RemoveConnector("mail", []string{"chat"}, func() error {
		if _, updateErr := s.updateRecord("agent-a", func(rec *config.AgentConfig) error {
			rec.Name = "Renamed"
			return nil
		}); updateErr != nil {
			t.Fatalf("rename: %v", updateErr)
		}
		return saveErr
	})
	if !errors.Is(err, saveErr) {
		t.Fatalf("err = %v, want the save error", err)
	}
	rec, err := s.Get("agent-a")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if rec.Name != "Renamed" {
		t.Fatalf("name = %q, want the other change kept", rec.Name)
	}
	ids := map[string]bool{}
	for _, b := range rec.Tools.MCP.Servers {
		ids[b.ID] = true
	}
	if !reflect.DeepEqual(ids, map[string]bool{"mail": true, "chat": true}) {
		t.Fatalf("bindings = %v, want mail and chat", ids)
	}
	want := map[string]config.ToolPolicy{"mcp_mail_*": config.ToolPolicyAsk, "mcp_chat_*": config.ToolPolicyDeny}
	if got := rec.Tools.Builtin.Policies; !reflect.DeepEqual(got, want) {
		t.Fatalf("policies = %v, want %v", got, want)
	}
}

// TestRemoveConnector_UnreadableRecordRefuses: an agent record that cannot
// be read may hold the assignment, so nothing is removed and it is named.
func TestRemoveConnector_UnreadableRecordRefuses(t *testing.T) {
	s := newTestStore(t)
	seedMailAgent(t, s)
	before := recordRaw(t, s, "agent-a")
	if err := os.WriteFile(filepath.Join(s.Dir(), "agent-broken.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write broken record: %v", err)
	}
	saved := false
	_, err := s.RemoveConnector("mail", nil, func() error { saved = true; return nil })
	if err == nil || !strings.Contains(err.Error(), "agent-broken") {
		t.Fatalf("err = %v, want it to name agent-broken", err)
	}
	var unreadable *UnreadableRecordsError
	if !errors.As(err, &unreadable) || !reflect.DeepEqual(unreadable.IDs, []string{"agent-broken"}) || unreadable.Server != "mail" {
		t.Fatalf("err = %#v, want an UnreadableRecordsError for mail with agent-broken", err)
	}
	if saved || !reflect.DeepEqual(recordRaw(t, s, "agent-a"), before) {
		t.Fatalf("saved = %v; the readable record must be untouched", saved)
	}
}

// TestRemoveConnector_OverlappingServersPutBack: after a failed save the
// entry another server got is gone and the old one is back, also when
// someone else changed the record meanwhile.
func TestRemoveConnector_OverlappingServersPutBack(t *testing.T) {
	for _, changed := range []bool{false, true} {
		s := newTestStore(t)
		want := map[string]config.ToolPolicy{"mcp_google_*": config.ToolPolicyAsk}
		mustCreate(t, s, "agent-a", removalAgent("A", []config.AgentMCPServerBinding{{ID: "google"}, {ID: "google_drive"}}, want))
		before := recordRaw(t, s, "agent-a")
		saveErr := errors.New("disk full")
		_, err := s.RemoveConnector("google", []string{"google_drive"}, func() error {
			handedOver := map[string]config.ToolPolicy{"mcp_google_drive_*": config.ToolPolicyAsk}
			if got := policiesOf(t, s, "agent-a"); !reflect.DeepEqual(got, handedOver) {
				t.Fatalf("policies before the save = %v, want %v", got, handedOver)
			}
			if !changed {
				return saveErr
			}
			_, updateErr := s.updateRecord("agent-a", func(rec *config.AgentConfig) error { rec.Name = "Renamed"; return nil })
			return errors.Join(saveErr, updateErr)
		})
		if !errors.Is(err, saveErr) {
			t.Fatalf("err = %v, want the save error", err)
		}
		if got := policiesOf(t, s, "agent-a"); !reflect.DeepEqual(got, want) {
			t.Fatalf("changed meanwhile = %v: policies = %v, want %v", changed, got, want)
		}
		if got := bindingsOf(t, s, "agent-a"); len(got) != 2 {
			t.Fatalf("changed meanwhile = %v: bindings = %v, want both", changed, got)
		}
		if !changed && !reflect.DeepEqual(recordRaw(t, s, "agent-a"), before) {
			t.Fatal("the unchanged record must be back byte for byte")
		}
	}
}

// TestRemoveMCPServers_SecondRecordFails: the record of the second agent
// cannot be written. Nothing is saved and the first agent gets back what it
// lost. When that write fails too, the error names the first agent, which
// stays without the assignment while the server is still configured; the
// next removal finishes the rest.
func TestRemoveMCPServers_SecondRecordFails(t *testing.T) {
	for _, putBackFails := range []bool{false, true} {
		t.Run(fmt.Sprintf("put back fails=%v", putBackFails), func(t *testing.T) {
			s := newTestStore(t)
			path := writeServers(t, s, "mail", "chat")
			ids := []string{"agent-a", "agent-b"}
			before := map[string][]byte{}
			for _, id := range ids {
				mustCreate(t, s, id, removalAgent(id, []config.AgentMCPServerBinding{{ID: "mail"}, {ID: "chat"}},
					map[string]config.ToolPolicy{"mcp_mail_*": config.ToolPolicyDeny}))
				before[id] = recordRaw(t, s, id)
			}
			diskErr := errors.New("disk full")
			writes := map[string]int{}
			restore := fileutil.SetWriteFaultForTest(func(path string, _ []byte) error {
				id := strings.TrimSuffix(filepath.Base(path), ".json")
				writes[id]++
				if id == "agent-b" || (id == "agent-a" && writes[id] == 2 && putBackFails) {
					return diskErr
				}
				return nil
			})
			t.Cleanup(restore)

			saves := 0
			save := func() error { saves++; return nil }
			agents, err := RemoveMCPServers(s.home, path, []string{"mail"}, save)
			restore()
			if !errors.Is(err, diskErr) || len(agents) != 0 || saves != 0 {
				t.Fatalf("agents = %v, err = %v, saves = %d, want none, the write error and no save", agents, err, saves)
			}
			if writes["agent-a"] != 2 || writes["agent-b"] != 1 {
				t.Fatalf("writes = %v, want agent-a written and put back, agent-b tried once", writes)
			}
			if got := recordRaw(t, s, "agent-b"); !reflect.DeepEqual(got, before["agent-b"]) {
				t.Fatalf("agent-b changed:\n%s", got)
			}
			if !putBackFails {
				if got := recordRaw(t, s, "agent-a"); !reflect.DeepEqual(got, before["agent-a"]) {
					t.Fatalf("agent-a after the put back:\n%s\nwant:\n%s", got, before["agent-a"])
				}
				return
			}
			if !strings.Contains(err.Error(), `taken out of "agent-a" could not be put back`) {
				t.Fatalf("err = %v, want it to name agent-a", err)
			}
			if got := bindingsOf(t, s, "agent-a"); len(got) != 1 || got[0].ID != "chat" {
				t.Fatalf("agent-a bindings = %v, want [chat]", got)
			}
			if got := policiesOf(t, s, "agent-a"); len(got) != 0 {
				t.Fatalf("agent-a policies = %v, want none", got)
			}
			agents, err = RemoveMCPServers(s.home, path, []string{"mail"}, save)
			if err != nil || saves != 1 || !reflect.DeepEqual(agents, []string{"agent-b"}) {
				t.Fatalf("second removal: agents = %v, err = %v, saves = %d", agents, err, saves)
			}
			for _, id := range ids {
				if got := bindingsOf(t, s, id); len(got) != 1 || got[0].ID != "chat" {
					t.Fatalf("%s bindings = %v, want [chat]", id, got)
				}
			}
		})
	}
}

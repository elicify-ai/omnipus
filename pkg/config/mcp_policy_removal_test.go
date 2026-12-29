// mcp_policy_removal_test.go: the MCP permission-key ownership rule used when
// a server is removed — its own wildcard key and its single-tool keys go,
// while every key of a similarly named server stays.

package config

import (
	"maps"
	"reflect"
	"testing"
)

func policyKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func ownedKeySet(t *testing.T, policies map[string]string, server string, others []string) map[string]bool {
	t.Helper()
	got := map[string]bool{}
	for _, k := range MCPServerOwnedPolicyKeys(policyKeys(policies), server, others) {
		if policies[k] == "" {
			t.Fatalf("owned key %q is not one of the given policy keys", k)
		}
		got[k] = true
	}
	return got
}

// TestMCPServerOwnedPolicyKeys_OverlappingNames pins the similar-name rule:
// removing mail must take only mail's keys — mail2 and mail_archive keep
// everything of theirs, including keys whose text starts with mail's prefix.
func TestMCPServerOwnedPolicyKeys_OverlappingNames(t *testing.T) {
	policies := map[string]string{
		"mcp_mail_*":            "ask",
		"mcp_mail2_*":           "ask",
		"mcp_mail_archive_*":    "deny",
		"mcp_mail_list":         "ask",
		"mcp_mail2_send":        "ask",
		"mcp_mail_archive_list": "allow",
		"bash":                  "allow",
	}
	got := ownedKeySet(t, policies, "mail", []string{"mail2", "mail_archive"})
	want := map[string]bool{"mcp_mail_*": true, "mcp_mail_list": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("owned keys for mail = %v, want exactly %v", got, want)
	}
}

// TestMCPServerOwnedPolicyKeys_ExactWildcardAlwaysOwned: the server's own
// wildcard key is always its own, whatever else is configured.
func TestMCPServerOwnedPolicyKeys_ExactWildcardAlwaysOwned(t *testing.T) {
	policies := map[string]string{
		"mcp_mail_*": "ask",
	}
	got := ownedKeySet(t, policies, "mail", []string{"mail2", "mail_archive"})
	if len(got) != 1 || !got["mcp_mail_*"] {
		t.Fatalf("owned keys = %v, want exactly mcp_mail_*", got)
	}
}

// TestMCPServerOwnedPolicyKeys_LongerNameUnconfigured: with no mail_archive
// server configured, an exact key inside mail's namespace names only mail
// and goes with it.
func TestMCPServerOwnedPolicyKeys_LongerNameUnconfigured(t *testing.T) {
	policies := map[string]string{
		"mcp_mail_*":            "ask",
		"mcp_mail_archive_list": "deny",
	}
	got := ownedKeySet(t, policies, "mail", nil)
	want := map[string]bool{"mcp_mail_*": true, "mcp_mail_archive_list": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("owned keys for mail = %v, want exactly %v", got, want)
	}
}

// TestMCPServerOwnedPolicyKeys_KeepsEverythingElse: wildcard keys of other
// servers, static tool keys and dot wildcards are never owned by an MCP
// server.
func TestMCPServerOwnedPolicyKeys_KeepsEverythingElse(t *testing.T) {
	policies := map[string]string{
		"mcp_mail2_*":        "ask",
		"mcp_mail_archive_*": "ask",
		"bash":               "allow",
		"system.*":           "ask",
	}
	got := ownedKeySet(t, policies, "mail", []string{"mail2", "mail_archive"})
	if len(got) != 0 {
		t.Fatalf("owned keys for mail = %v, want none of the others' keys", got)
	}
}

// TestMCPServerOwnedPolicyKeys_MostSpecificServerWins: with mail still
// configured, removing mail_archive takes mail_archive's single-tool key,
// although that key's text also starts with mail's prefix.
func TestMCPServerOwnedPolicyKeys_MostSpecificServerWins(t *testing.T) {
	policies := map[string]string{
		"mcp_mail_*":            "ask",
		"mcp_mail_list":         "ask",
		"mcp_mail_archive_*":    "deny",
		"mcp_mail_archive_list": "allow",
	}
	got := ownedKeySet(t, policies, "mail_archive", []string{"mail"})
	want := map[string]bool{"mcp_mail_archive_*": true, "mcp_mail_archive_list": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("owned keys for mail_archive = %v, want exactly %v", got, want)
	}
}

// TestMCPServerOwnedPolicyKeys_DisplayName: a server named "My Mail" offers
// its tools as mcp_my_mail_<tool>, so those keys are its own too. When a
// second server has the same form in tool names, a shared key stays.
func TestMCPServerOwnedPolicyKeys_DisplayName(t *testing.T) {
	policies := map[string]string{
		"mcp_My Mail_*":             "ask",
		"mcp_my_mail_*":             "deny",
		"mcp_my_mail_list_0a1b2c3d": "deny",
		"mcp_my_other_list":         "ask",
	}
	got := ownedKeySet(t, policies, "My Mail", []string{"my"})
	want := map[string]bool{"mcp_My Mail_*": true, "mcp_my_mail_*": true, "mcp_my_mail_list_0a1b2c3d": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("owned keys for My Mail = %v, want exactly %v", got, want)
	}
	got = ownedKeySet(t, policies, "My Mail", []string{"my_mail"})
	if want = map[string]bool{"mcp_My Mail_*": true}; !reflect.DeepEqual(got, want) {
		t.Fatalf("owned keys beside my_mail = %v, want exactly %v", got, want)
	}
}

// TestMCPServerOwnedPolicyKeys_NameEndsAtTheSeparator: a leftover key of
// mail2 is not mail's, also when no mail2 server is configured any more.
func TestMCPServerOwnedPolicyKeys_NameEndsAtTheSeparator(t *testing.T) {
	policies := map[string]string{"mcp_mail2_send": "ask", "mcp_mailbox": "ask"}
	if got := ownedKeySet(t, policies, "mail", nil); len(got) != 0 {
		t.Fatalf("owned keys for mail = %v, want none", got)
	}
}

// TestDropMCPServerPolicies_OverlappingServers: which stored entries go with
// a removed server and which stay, by their value and the servers left.
func TestDropMCPServerPolicies_OverlappingServers(t *testing.T) {
	type policies = map[string]ToolPolicy
	tests := []struct {
		name       string
		server     string
		others     []string
		have, want policies
	}{
		{
			// mcp_github_search is the tool "search" of github: the tools of
			// github_search are all named mcp_github_search_<tool>.
			name: "github_search beside github", server: "github_search", others: []string{"github"},
			have: policies{"mcp_github_*": ToolPolicyAllow, "mcp_github_search": ToolPolicyDeny, "mcp_github_search_*": ToolPolicyAsk, "mcp_github_search_code": ToolPolicyAllow},
			want: policies{"mcp_github_*": ToolPolicyAllow, "mcp_github_search": ToolPolicyDeny, "mcp_github_search_*": ToolPolicyAsk},
		},
		{
			name: "github_search beside github, tool allowed", server: "github_search", others: []string{"github"},
			have: policies{"mcp_github_search": ToolPolicyAllow, "mcp_github_search_*": ToolPolicyAsk},
			want: policies{"mcp_github_search": ToolPolicyAllow, "mcp_github_search_*": ToolPolicyAsk},
		},
		{
			name: "github beside github_search", server: "github", others: []string{"github_search"},
			have: policies{"mcp_github_*": ToolPolicyAllow, "mcp_github_search": ToolPolicyDeny, "mcp_github_search_*": ToolPolicyAsk, "mcp_github_search_code": ToolPolicyDeny},
			want: policies{"mcp_github_search_*": ToolPolicyAsk, "mcp_github_search_code": ToolPolicyDeny},
		},
		{
			// google can have a tool "drive_upload", which has the same name.
			name: "google_drive beside google", server: "google_drive", others: []string{"google"},
			have: policies{
				"mcp_google_*": ToolPolicyAllow, "mcp_google_drive_*": ToolPolicyAsk, "mcp_google_drive_upload": ToolPolicyDeny,
				"mcp_google_drive_share": ToolPolicyAsk, "mcp_google_drive_list": ToolPolicyAllow,
				"mcp_google_drive_admin_*": ToolPolicyDeny, "mcp_google_drive_read_*": ToolPolicyAllow,
			},
			want: policies{
				"mcp_google_*": ToolPolicyAllow, "mcp_google_drive_*": ToolPolicyAsk, "mcp_google_drive_upload": ToolPolicyDeny,
				"mcp_google_drive_share": ToolPolicyAsk, "mcp_google_drive_admin_*": ToolPolicyDeny,
			},
		},
		{
			name: "google_drive alone", server: "google_drive", others: []string{"mail"},
			have: policies{"mcp_google_drive_*": ToolPolicyAsk, "mcp_google_drive_upload": ToolPolicyDeny, "mcp_google_drive_share": ToolPolicyAsk},
			want: policies{},
		},
		{
			name: "mail with a narrower wildcard", server: "mail", others: []string{"mail2"},
			have: policies{"mcp_mail_*": ToolPolicyAsk, "mcp_mail_read_*": ToolPolicyAllow, "mcp_mail_send_*": ToolPolicyDeny, "mcp_mail2_read_*": ToolPolicyAllow},
			want: policies{"mcp_mail2_read_*": ToolPolicyAllow},
		},
		{
			name: "mail beside mail_read", server: "mail", others: []string{"mail_read"},
			have: policies{"mcp_mail_*": ToolPolicyAsk, "mcp_mail_read_*": ToolPolicyAllow},
			want: policies{"mcp_mail_read_*": ToolPolicyAllow},
		},
		{
			name: "google beside google_drive", server: "google", others: []string{"google_drive"},
			have: policies{"mcp_*": ToolPolicyDeny, "mcp_google_*": ToolPolicyDeny, "mcp_google_drive_*": ToolPolicyAllow, "mcp_google_list": ToolPolicyDeny},
			want: policies{"mcp_*": ToolPolicyDeny, "mcp_google_drive_*": ToolPolicyAllow},
		},
		{
			name: "google beside google_drive without an own entry", server: "google", others: []string{"google_drive", "google_mail", "mail"},
			have: policies{"mcp_google_*": ToolPolicyAllow, "mcp_google_mail_*": ToolPolicyAsk, "mcp_google_drive_upload": ToolPolicyDeny},
			want: policies{"mcp_google_drive_*": ToolPolicyAllow, "mcp_google_mail_*": ToolPolicyAsk, "mcp_google_drive_upload": ToolPolicyDeny},
		},
		{
			name: "narrower wildcard decides for another server", server: "google", others: []string{"google_drive_team"},
			have: policies{"mcp_google_*": ToolPolicyDeny, "mcp_google_drive_*": ToolPolicyAllow},
			want: policies{"mcp_google_drive_team_*": ToolPolicyAllow},
		},
		{
			name: "between two servers", server: "google_drive", others: []string{"google", "google_drive_team"},
			have: policies{"mcp_google_*": ToolPolicyAsk, "mcp_google_drive_*": ToolPolicyAllow},
			want: policies{"mcp_google_*": ToolPolicyAsk, "mcp_google_drive_team_*": ToolPolicyAllow},
		},
		{
			name: "entry without a server of that name", server: "google_drive", others: []string{"mail"},
			have: policies{"mcp_google_*": ToolPolicyDeny, "mcp_google_drive_*": ToolPolicyAsk},
			want: policies{"mcp_google_*": ToolPolicyDeny},
		},
		{
			name: "display names", server: "Google", others: []string{"Google Drive"},
			have: policies{"mcp_Google_*": ToolPolicyAsk, "mcp_google_*": ToolPolicyAsk, "mcp_google_mail_*": ToolPolicyAsk},
			want: policies{"mcp_google_drive_*": ToolPolicyAsk},
		},
		{
			name: "mail and github", server: "mail", others: []string{"github"},
			have: policies{"mcp_*": ToolPolicyAsk, "mcp_mail_*": ToolPolicyDeny, "mcp_mail_list": ToolPolicyAsk, "mcp_github_*": ToolPolicyDeny},
			want: policies{"mcp_*": ToolPolicyAsk, "mcp_github_*": ToolPolicyDeny},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			left, both := maps.Clone(tt.have), maps.Clone(tt.have)
			dropped := DropMCPServerPolicies(left, tt.server, tt.others)
			if !reflect.DeepEqual(left, tt.want) {
				t.Errorf("entries left = %v, want %v", left, tt.want)
			}
			maps.DeleteFunc(both, func(key string, _ ToolPolicy) bool { _, stays := tt.want[key]; return stays })
			if !reflect.DeepEqual(dropped, both) {
				t.Errorf("entries returned = %v, want %v", dropped, both)
			}
		})
	}
}

// TestDropMCPServerPolicies_OverlappingServersOneAfterTheOther: whichever of
// two servers goes first, nothing is left of either once both are gone.
func TestDropMCPServerPolicies_OverlappingServersOneAfterTheOther(t *testing.T) {
	for _, order := range [][]string{{"google", "google_drive"}, {"google_drive", "google"}} {
		t.Run(order[0]+" first", func(t *testing.T) {
			left := map[string]ToolPolicy{
				"mcp_*": ToolPolicyDeny, "mcp_mail_*": ToolPolicyAsk,
				"mcp_google_*": ToolPolicyAsk, "mcp_google_list": ToolPolicyDeny,
				"mcp_google_drive_*": ToolPolicyDeny, "mcp_google_drive_upload": ToolPolicyAsk, "mcp_google_drive_read_*": ToolPolicyAllow,
			}
			DropMCPServerPolicies(left, order[0], []string{order[1], "mail"})
			DropMCPServerPolicies(left, order[1], []string{"mail"})
			want := map[string]ToolPolicy{"mcp_*": ToolPolicyDeny, "mcp_mail_*": ToolPolicyAsk}
			if !reflect.DeepEqual(left, want) {
				t.Fatalf("entries left = %v, want %v", left, want)
			}
		})
	}
}

// TestStripMCPServerPolicyKeys_OverlappingServers is the same rule on a
// config.json document, whose values are plain JSON strings.
func TestStripMCPServerPolicyKeys_OverlappingServers(t *testing.T) {
	doc := map[string]any{
		"tools": map[string]any{"mcp": map[string]any{"servers": map[string]any{"google": map[string]any{}}}},
		"sandbox": map[string]any{"tool_policies": map[string]any{
			"mcp_google_drive_*": "ask", "mcp_google_drive_upload": "deny", "mcp_google_drive_list": "allow",
		}},
	}
	if err := StripMCPServerPolicyKeys(doc, "google_drive"); err != nil {
		t.Fatalf("StripMCPServerPolicyKeys: %v", err)
	}
	sandbox, _ := doc["sandbox"].(map[string]any)
	want := map[string]any{"mcp_google_drive_*": "ask", "mcp_google_drive_upload": "deny"}
	if !reflect.DeepEqual(sandbox["tool_policies"], want) {
		t.Fatalf("entries left = %v, want %v", sandbox["tool_policies"], want)
	}
}

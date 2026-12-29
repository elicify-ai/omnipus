// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// The D8 classifier extracts the literal hosts a command names (founder
// decision B, point 1); the per-call proxy grant still needs this extraction.
package tools

import "testing"

func TestExtractNetworkHosts(t *testing.T) {
	cases := []struct {
		name    string
		command string
		want    []string
	}{
		{"curl https URL", "curl -sI https://example.com", []string{"example.com"}},
		{"curl https URL with path", "curl https://example.com/api/v1?x=1", []string{"example.com"}},
		{"wget http URL", "wget http://example.com/file.tar.gz", []string{"example.com"}},
		{"two distinct URLs, de-duplicated", "curl https://a.example && curl https://a.example && curl https://b.example",
			[]string{"a.example", "b.example"}},
		{"ssh user@host", "ssh git@example.com", []string{"example.com"}},
		{"scp remote source", "scp user@example.com:/remote/file /tmp/local", []string{"example.com"}},
		{"rsync remote dest, local source ignored", "rsync -av ./local/ user@example.com:/remote/", []string{"example.com"}},
		{"blind network need — npm install has no literal host", "npm install", nil},
		{"blind network need — plain git push", "git push", nil},
		{"scp with two local paths has no host", "scp ./a ./b", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractNetworkHosts(tc.command)
			if len(got) != len(tc.want) {
				t.Fatalf("ExtractNetworkHosts(%q) = %v, want %v", tc.command, got, tc.want)
			}
			for i, h := range tc.want {
				if got[i] != h {
					t.Errorf("ExtractNetworkHosts(%q)[%d] = %q, want %q", tc.command, i, got[i], h)
				}
			}
		})
	}
}

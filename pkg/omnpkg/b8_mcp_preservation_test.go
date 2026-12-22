package omnpkg_test

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// B8T-17 / D-B4-3 / S-34: both transports, every carried-name equivalence
// class. The real connector kind and on-disk private store remain real;
// fake Host is the config persistence edge, not an HTTP/audit claim.
func TestB8MCP_PerNameLiteralAndReferencePreservation(t *testing.T) {
	for _, place := range []string{"env", "headers"} {
		for _, state := range []string{"literal_only", "reference_only", "both", "neither"} {
			t.Run(place+"_"+state, func(t *testing.T) {
				h := newCredHost(t)
				h.RunCtx.Mode = "replace"
				private, err := omnpkg.OpenDirStore(filepath.Join(h.Home(), "b8-private"))
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, private.Close()) })
				h.RunCtx.Private = private
				canary := "CANARY_MCP_LITERAL"
				if place == "headers" {
					canary = "CANARY_MCP_HEADER"
				}
				literal := state == "literal_only" || state == "both"
				reference := state == "reference_only" || state == "both"
				literals := map[string]string{"DROPPED": canary + "_DROPPED"}
				refs := map[string]string{"DROPPED": "retained-dropped-reference"}
				if literal {
					literals["KEEP"] = canary
				}
				if reference {
					refs["KEEP"] = "retained-carried-reference"
				}
				h.Credentials = []string{"retained-dropped-reference", "retained-carried-reference"}
				old := config.MCPServerConfig{Enabled: true, Type: "stdio", Command: "old-command", Env: literals, EnvRefs: refs}
				rec := stdioRecord("b8server", "KEEP")
				want := config.MCPServerConfig{Enabled: false, Type: "stdio", Command: "new-command", Args: rec.Args}
				rec.Command = "new-command"
				wantLiteral := map[string]string(nil)
				wantRefs := map[string]string(nil)
				if literal {
					wantLiteral = map[string]string{"KEEP": canary}
				}
				if reference {
					wantRefs = map[string]string{"KEEP": "retained-carried-reference"}
				} else if !literal {
					wantRefs = map[string]string{"KEEP": "mcp_b8server_KEEP"}
				}
				if place == "headers" {
					old = config.MCPServerConfig{Enabled: true, Type: "http", URL: "https://example.invalid/old", Headers: literals, HeaderRefs: refs}
					rec = omnpkg.ConnectorRecord{Schema: 1, Name: "b8server", Type: "http", URL: "https://example.invalid/new", EnvNames: []string{}, HeaderNames: []string{"KEEP"}}
					if !reference && !literal {
						wantRefs = map[string]string{"KEEP": "mcp_b8server_header_KEEP"}
					}
					want = config.MCPServerConfig{Enabled: false, Type: "http", URL: "https://example.invalid/new", Headers: wantLiteral, HeaderRefs: wantRefs}
				} else {
					want.Env, want.EnvRefs = wantLiteral, wantRefs
				}
				h.Config.Tools.MCP.Servers["b8server"] = old
				oldJSON, err := json.Marshal(old)
				require.NoError(t, err)
				items, err := planAndWrite(t, h, rec)
				require.NoError(t, err)
				require.Len(t, items, 1)
				gotJSON, err := json.Marshal(h.Config.Tools.MCP.Servers["b8server"])
				require.NoError(t, err)
				wantJSON, err := json.Marshal(want)
				require.NoError(t, err)
				require.JSONEq(t, string(wantJSON), string(gotJSON), "complete replacement entry: carried per-name data only, switched off")
				r, err := private.Open(items[0].Before)
				require.NoError(t, err)
				image, readErr := io.ReadAll(r)
				require.NoError(t, readErr)
				require.NoError(t, r.Close())
				require.JSONEq(t, string(oldJSON), string(image), "whole old entry, including dropped names and their private values")
				require.True(t, bytes.Contains(image, []byte(canary)), "positive control: real before-image contains the deliberately private literal")
				public, err := json.Marshal(h.Checkpoints)
				require.NoError(t, err)
				require.False(t, bytes.Contains(public, []byte(canary)), "journal checkpoints contain only opaque private-file names, never values")
				leaked := append(append([]byte(nil), public...), []byte(canary)...)
				require.True(t, bytes.Contains(leaked, []byte(canary)), "checkpoint scanner detects a deliberate leak")
			})
		}
	}
}

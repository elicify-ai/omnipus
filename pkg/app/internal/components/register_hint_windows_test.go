// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build windows

package components_test

// T-129 Windows twin (office-preview spec §3.8 BR-2.7; B-88): on Windows the
// BR-2.7 restart hint is never printed, not even under the confined model.
// This is a CONTROL: it proves the hint is gated to Linux rather than
// sprayed from shared code. It registers a PDF renderer release through
// `omnipus pdf-renderer register` (stage 3: the one component command).

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/app/internal/components"
	"github.com/stretchr/testify/require"
)

func TestT129_WindowsRegisterPrintsNoHintEvenWhenConfined(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_CONFIG", filepath.Join(home, "config.json"))
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"),
		[]byte(`{"version":1,"sandbox":{"filesystem_model":"confined"}}`), 0o600))

	// An unpacked renderer release: a packaged manifest plus the
	// fingerprinted program. The digest follows the documented formula
	// ("sorted \"<path> <sha256>\\n\" lines"), written out by hand so the
	// fixture never calls the code under test for its oracle.
	folder := t.TempDir()
	program := filepath.Join(folder, "omnipus-pdfium")
	require.NoError(t, os.WriteFile(program, []byte("t129 fixture renderer"), 0o755))
	raw, err := os.ReadFile(program)
	require.NoError(t, err)
	sum := sha256.Sum256(raw)
	files := map[string]string{"omnipus-pdfium": hex.EncodeToString(sum[:])}
	listSum := sha256.Sum256([]byte("omnipus-pdfium " + files["omnipus-pdfium"] + "\n"))
	manifest := map[string]any{
		"schema": 1, "component": "pdf-renderer", "version": "129.0+t129",
		"build_id": "t129-build", "protocol_version": 1,
		"platform": runtime.GOOS + "-" + runtime.GOARCH, "executable": "omnipus-pdfium",
		"files": files, "file_list_sha256": hex.EncodeToString(listSum[:]),
		"trust": "packaged",
	}
	data, err := json.Marshal(manifest)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(folder, "manifest.json"), data, 0o600))
	root, err := filepath.EvalSymlinks(folder)
	require.NoError(t, err)

	var out, errOut bytes.Buffer
	cmd := components.NewPDFRendererCommand()
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs([]string{"register", folder})
	require.NoError(t, cmd.Execute(), "T-129 Windows twin: the registration itself must succeed")

	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	require.Len(t, lines, 1, "T-129 Windows twin: exactly the Registered line; got %q", out.String())
	require.Equal(t, "Registered pdf-renderer 129.0+t129 from "+root, lines[0])
	require.FileExists(t, filepath.Join(home, "system", "components", "pdf-renderer", "manifest.json"))
	require.Empty(t, errOut)
}

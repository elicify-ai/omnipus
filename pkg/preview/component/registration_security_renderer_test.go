// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package component_test

// Stage 3 (#2054) replacement tests B1, B1b and the registration pin for the
// PDF renderer, written from the spec and the delete rows (stage 3 spec AD-4
// writer exclusion; R3.2 keeps `omnipus pdf-renderer register`), not from the
// code. They replace the LibreOffice-only rows
// TestOfficeRegistration_WritableCandidateRefusedBeforeVersionProbe,
// TestOfficeRegistration_ExecutableSymlinkOutsideRefused and
// TestOfficeRegistrationPin_RegisterOfficeStillWritesOperatorManifestIntoHome.
//
// The tests choose the registration's program path explicitly
// (RegisterOptions.Program), so the own folder is a temp folder and nothing
// depends on where the test binary lives. Each runs for linux (own-folder
// rule applies), darwin and windows (it does not): the writer exclusion and
// the regular-file rule must hold on all three.

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

// rendererRegLayout stages a program file P/bin/omnipus and returns it with
// OWN = P/share/omnipus (created), under a fresh temp folder.
func rendererRegLayout(t *testing.T) (base, program, own string) {
	t.Helper()
	base = t.TempDir()
	program = filepath.Join(base, "usr", "bin", "omnipus")
	own = filepath.Join(base, "usr", "share", "omnipus")
	require.NoError(t, os.MkdirAll(filepath.Dir(program), 0o755))
	require.NoError(t, os.WriteFile(program, []byte("#!/bin/sh\nexit 0\n"), 0o755))
	require.NoError(t, os.MkdirAll(own, 0o755))
	return base, program, own
}

func rendererRegOpts(home, folder, program, goos string, roots []component.WriteRoot) component.RegisterOptions {
	return component.RegisterOptions{Home: home, Folder: folder, Operator: "stage3-op", GOOS: goos, Program: program, WriteRoots: roots}
}

// writableSentence is the spec's AD-4 refusal text for the PDF renderer.
func writableSentence(grant string) string {
	return "pdf renderer folder is writable by an agent (" + grant + "); choose a folder no agent can write"
}

// B1: a renderer folder an agent can write is refused, before anything in the
// folder is read, and nothing is written into the data home.
func TestRendererRegistration_AgentWritableFolderRefused(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		t.Run(goos, func(t *testing.T) {
			base, program, own := rendererRegLayout(t)
			folder := filepath.Join(own, "pdfium-writable")
			t131gRendererFixture(t, folder)
			registeredManifest := func(home string) string {
				return filepath.Join(component.RegisteredDir(home, component.KindPDFRenderer), component.ManifestFile)
			}

			// A link that lives elsewhere and leads into the folder.
			link := filepath.Join(base, "links", "agent-alias")
			require.NoError(t, os.MkdirAll(filepath.Dir(link), 0o755))
			require.NoError(t, os.Symlink(folder, link))

			grants := []component.WriteRoot{
				{Path: folder, Grant: "grant equal to the folder"},
				{Path: own, Grant: "grant on the parent"},
				{Path: link, Grant: "grant reached through a link"},
			}
			for _, grant := range grants {
				t.Run(grant.Grant, func(t *testing.T) {
					home := t.TempDir()
					m, err := component.RegisterRenderer(rendererRegOpts(home, folder, program, goos, []component.WriteRoot{grant}))
					require.Nil(t, m)
					require.EqualError(t, err, writableSentence(grant.Grant))
					require.NoFileExists(t, registeredManifest(home), "a refused registration writes nothing into the data home")
					require.NoDirExists(t, component.RegisteredDir(home, component.KindPDFRenderer))
				})
			}

			// Order: with the release manifest gone and the folder still
			// writable, the answer is still the writable sentence. A check
			// that read the folder first would say "not an Omnipus PDF
			// renderer release folder" instead.
			t.Run("refusal comes before anything in the folder is read", func(t *testing.T) {
				home := t.TempDir()
				noManifest := filepath.Join(own, "pdfium-no-manifest")
				require.NoError(t, os.MkdirAll(noManifest, 0o755))
				m, err := component.RegisterRenderer(rendererRegOpts(home, noManifest, program, goos,
					[]component.WriteRoot{{Path: noManifest, Grant: "grant on a folder with no manifest"}}))
				require.Nil(t, m)
				require.EqualError(t, err, writableSentence("grant on a folder with no manifest"))
				require.NotContains(t, err.Error(), "not an Omnipus PDF renderer release folder")
			})

			// Control: the same folder with a grant elsewhere registers, and
			// its record lands in the data home, never in the folder.
			t.Run("control: no overlapping grant registers", func(t *testing.T) {
				home := t.TempDir()
				elsewhere := filepath.Join(base, "somewhere-else")
				require.NoError(t, os.MkdirAll(elsewhere, 0o755))
				m, err := component.RegisterRenderer(rendererRegOpts(home, folder, program, goos,
					[]component.WriteRoot{{Path: elsewhere, Grant: "unrelated grant"}}))
				require.NoError(t, err)
				require.NotNil(t, m)
				require.FileExists(t, registeredManifest(home))
			})
		})
	}
}

// B1b: a renderer program that is a link to a byte-identical file outside the
// folder is refused at registration, and nothing is written.
func TestRendererRegistration_ExecutableSymlinkOutsideRefused(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		t.Run(goos, func(t *testing.T) {
			base, program, own := rendererRegLayout(t)
			folder := filepath.Join(own, "pdfium-link")
			t131gRendererFixture(t, folder)
			exe := filepath.Join(folder, "omnipus-pdfium")

			// Control first: the untouched folder registers.
			controlHome := t.TempDir()
			_, err := component.RegisterRenderer(rendererRegOpts(controlHome, folder, program, goos, nil))
			require.NoError(t, err, "control: the unchanged release folder registers")

			// Replace the program with a link to an identical file outside.
			original, err := os.ReadFile(exe)
			require.NoError(t, err)
			outside := filepath.Join(base, "outside-copy")
			require.NoError(t, os.WriteFile(outside, original, 0o755))
			require.NoError(t, os.Remove(exe))
			require.NoError(t, os.Symlink(outside, exe))
			linkInfo, err := os.Stat(exe)
			require.NoError(t, err)
			outsideInfo, err := os.Stat(outside)
			require.NoError(t, err)
			require.True(t, os.SameFile(linkInfo, outsideInfo), "instrument: the link leads to the identical outside file, so a content hash alone would match")

			home := t.TempDir()
			m, err := component.RegisterRenderer(rendererRegOpts(home, folder, program, goos, nil))
			require.Nil(t, m)
			require.Error(t, err)
			require.Contains(t, err.Error(), "is not a regular file")
			require.NoDirExists(t, component.RegisteredDir(home, component.KindPDFRenderer), "nothing is written for a refused registration")
		})
	}
}

// Pin: registration writes the operator record into Omnipus's data home and
// never into the program folder.
func TestRendererRegistrationPin_RegisterRendererWritesOperatorManifestIntoHome(t *testing.T) {
	_, program, own := rendererRegLayout(t)
	root := filepath.Join(own, "pdfium-pin")
	t131gRendererFixture(t, root)

	home := t.TempDir()
	manifest, err := component.RegisterRenderer(component.RegisterOptions{
		Home: home, Folder: root, Operator: "stage3-pin", GOOS: "linux", Program: program,
	})
	require.NoError(t, err)
	require.NotNil(t, manifest)

	registered, err := filepath.EvalSymlinks(root)
	require.NoError(t, err)
	require.Equal(t, component.TrustOperatorRegistered, manifest.Trust, "registration records operator trust, never packaged")
	require.Equal(t, registered, manifest.Root, "the record holds the verified absolute root")
	require.Equal(t, "stage3-pin", manifest.RegisteredBy)

	manifestFile := filepath.Join(component.RegisteredDir(home, component.KindPDFRenderer), component.ManifestFile)
	data, readErr := os.ReadFile(manifestFile)
	if errors.Is(readErr, os.ErrNotExist) {
		t.Fatalf("operator manifest missing at %s", manifestFile)
	}
	require.NoError(t, readErr)
	parsed, parseErr := component.ParseManifest(data, component.KindPDFRenderer)
	require.NoError(t, parseErr)
	require.Equal(t, registered, parsed.Root, "the stored record re-validates against the registered root")
	require.Equal(t, component.TrustOperatorRegistered, parsed.Trust)

	// The folder keeps its own packaged manifest and gains no operator one.
	shipped, err := os.ReadFile(filepath.Join(root, component.ManifestFile))
	require.NoError(t, err)
	shippedParsed, err := component.ParseManifest(shipped, component.KindPDFRenderer)
	require.NoError(t, err)
	require.Equal(t, component.TrustPackaged, shippedParsed.Trust, "registration never rewrites the manifest inside the program folder")
}

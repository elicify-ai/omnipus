package credentials

// Oracle CA106/R4:
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md,
// ruling 106, Shape; /workspace/logs/1094/spec-b4-connectors.md, R4.
// This file adds only the three assigned gap rows. The worker21 files stay
// unchanged. Their existing slot must be bound to the REAL ReferencedNames
// export in a new test file when BE5 builds it; no fake implementation belongs
// here. Until then each row is missing-implementation RED, not behaviour proof.

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

func authorCReferencedNames(t *testing.T, cfg *config.Config) []string {
	t.Helper()
	if worker21ReferencedNamesImplementation == nil {
		t.Fatal("BLOCKED: credentials.ReferencedNames not built — required by CA ruling 106 and /workspace/logs/1094/spec-b4-connectors.md R4; bind worker21ReferencedNamesImplementation to the real export, never a fake")
	}
	got, err := worker21ReferencedNamesImplementation(cfg)
	// Oracle CA106/R4: valid configured names need no credential resolution.
	require.NoError(t, err, "names-only enumeration must succeed for this valid config")
	return got
}

// Oracle CA106/R4: ReferencedNames never calls the store, even when every
// reference names a credential absent from an isolated installation.
func Test1094ReferencedNames_GapsNeverTouchesStore(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	storePath := filepath.Join(home, "credentials.json")
	assertNoStoreFiles := func() {
		t.Helper()
		for _, path := range []string{storePath, storePath + ".lock", filepath.Join(home, "master.key")} {
			_, err := os.Stat(path)
			require.True(t, errors.Is(err, os.ErrNotExist), "names-only enumeration must leave store/key/lock path absent: %s; stat error: %v", path, err)
		}
	}
	assertNoStoreFiles()
	t.Cleanup(assertNoStoreFiles)

	forbidden := errors.New("authorC fixture: credential store access is forbidden")
	var mu sync.Mutex
	storeReads, boundSourceCalls := 0, 0
	originalRead := readStoreFileFn
	readStoreFileFn = func(_ string) ([]byte, error) {
		mu.Lock()
		storeReads++
		mu.Unlock()
		return nil, forbidden
	}
	t.Cleanup(func() { readStoreFileFn = originalRead })

	// Instrument control, not a ReferencedNames oracle: a real store-opening
	// probe must hit the observer, including when its error could be swallowed.
	probe := NewStore(storePath)
	err := probe.UnlockWithKey(make([]byte, keyLen))
	require.True(t, errors.Is(err, forbidden), "fixture must intercept the real store unlock probe; got %v", err)
	mu.Lock()
	controlReads := storeReads
	storeReads = 0
	mu.Unlock()
	require.Equal(t, 1, controlReads, "fixture must observe exactly its one calibration read")

	boundSource := func() ([]string, error) {
		mu.Lock()
		boundSourceCalls++
		mu.Unlock()
		return nil, forbidden
	}
	_, err = boundSource()
	require.True(t, errors.Is(err, forbidden), "fixture bound source must reject credential resolution")
	mu.Lock()
	controlSourceCalls := boundSourceCalls
	boundSourceCalls = 0
	mu.Unlock()
	require.Equal(t, 1, controlSourceCalls, "fixture must observe exactly its one source calibration call")
	t.Logf("store observer control: probe reads=%d, bound-source calls=%d; measurement counters reset", controlReads, controlSourceCalls)

	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "fixture", APIKeyRef: "C_MISSING_PROVIDER"},
	}}
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"fixture": {
			EnvRefs:    map[string]string{"TOKEN": "C_MISSING_ENV"},
			HeaderRefs: map[string]string{"Authorization": "C_MISSING_HEADER"},
		},
	}
	cfg.SetStoredSensitiveSource(boundSource)
	// Cleanup runs even when the missing-symbol fatal terminates this row.
	// This hook observes opening/version probes, not every direct os.ReadFile;
	// the absent store and bound-source trap are additional independent checks.
	t.Cleanup(func() {
		mu.Lock()
		reads, calls := storeReads, boundSourceCalls
		mu.Unlock()
		t.Logf("store observer measurement: probe reads=%d, bound-source calls=%d", reads, calls)
		require.Equal(t, 0, reads, "CA106: ReferencedNames must not probe/open a credential store, even if it ignores the probe error")
		require.Equal(t, 0, calls, "CA106: ReferencedNames must not invoke the config-bound credential-store source")
	})

	got := authorCReferencedNames(t, cfg)
	require.ElementsMatch(t, []string{"C_MISSING_PROVIDER", "C_MISSING_ENV", "C_MISSING_HEADER"}, got,
		"CA106/R4: return exactly the configured names even though none exists in a store; no ordering contract")
}

// Oracle CA106/R4: trim reference values and drop empty values across the
// shared provider walk and both MCP reference maps, not just one source.
func Test1094ReferencedNames_GapsTrimsAndDropsWhitespace(t *testing.T) {
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "fixture-padded", APIKeyRef: "  C_PADDED_PROVIDER "},
		{Provider: "fixture-blank", APIKeyRef: "   "},
	}}
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"fixture": {
			EnvRefs: map[string]string{
				"TOKEN": " C_PADDED_ENV  ",
				"BLANK": "   ",
			},
			HeaderRefs: map[string]string{
				"Authorization": "  C_PADDED_HEADER  ",
				"X-Blank":       "   ",
			},
		},
	}

	got := authorCReferencedNames(t, cfg)
	require.ElementsMatch(t, []string{"C_PADDED_PROVIDER", "C_PADDED_ENV", "C_PADDED_HEADER"}, got,
		"CA106: only the three trimmed nonempty names may remain, with exact multiplicity and no ordering contract")
}

// Oracle CA106/R4: a name repeated within the provider list and across MCP
// EnvRefs/HeaderRefs appears once, not once per occurrence or per source.
func Test1094ReferencedNames_GapsDeduplicatesAcrossSourcesAndWithinList(t *testing.T) {
	const name = "C_DUPLICATED_REFERENCE"
	cfg := &config.Config{Providers: []*config.ModelConfig{
		{Provider: "fixture-a", APIKeyRef: name},
		{Provider: "fixture-b", APIKeyRef: name},
	}}
	cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
		"fixture": {
			EnvRefs:    map[string]string{"TOKEN_A": name, "TOKEN_B": name},
			HeaderRefs: map[string]string{"Authorization": name},
		},
	}

	got := authorCReferencedNames(t, cfg)
	require.Len(t, got, 1, "CA106: all occurrences of the same name must collapse to exactly one result")
	require.ElementsMatch(t, []string{name}, got, "CA106: the sole result must be the referenced name")
}

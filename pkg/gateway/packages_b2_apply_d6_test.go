package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// B2 Dataset D6 (spec "D6 — Multi-agent canaries"): per agent, one connector
// secret value, one environment-variable value, one stored credential and one
// header value. The program token belongs to S1 and joins this list when S1
// lands. Every value is unique per agent, so a hit names the agent whose secret
// escaped. The B1 dataset (b1D6Canaries: the credential store, master key, CLI
// token, auth.json, provider key and channel token) is planted too, because the
// spec extends B1's canary dataset to operation records.
//
// CHECK F4 / M14: B2-S-058 requires that the operation record "contains no D6
// canary"; the first version never scanned it.

// b2D6Kinds are the four per-agent secrets of the spec's D6 dataset.
var b2D6Kinds = []string{"CONNECTOR_SECRET", "ENV_VALUE", "STORED_CREDENTIAL", "HEADER_VALUE"}

// b2D6AgentCanaries returns the per-agent canary values for agents A, B, C, ...
func b2D6AgentCanaries(agents int) map[string]string {
	out := map[string]string{}
	for i := 0; i < agents; i++ {
		letter := string(rune('A' + i))
		for _, kind := range b2D6Kinds {
			out["B2_D6_"+letter+"_"+kind] = "CANARY_B2_" + letter + "_" + kind
		}
	}
	return out
}

// b2PlantD6 plants the B1 canaries at their real store locations under home and
// each agent's secrets in the process environment, where the code under test
// could read them, and returns every canary value for the scan. Each plant is
// verified before the feature runs: an unplanted canary proves nothing.
func b2PlantD6(t *testing.T, home string, agents int) []string {
	t.Helper()
	b1SeedD6Sources(t, home)
	dataset := append(append([]string{}, b1D6Canaries...), b1EncodedKeyCanaries...)
	for name, value := range b2D6AgentCanaries(agents) {
		t.Setenv(name, value)
		require.Equal(t, value, os.Getenv(name), "the D6 seed %s is planted before the feature runs", name)
		dataset = append(dataset, value)
	}
	return dataset
}

// b2D6Hits returns every canary of dataset found in text, plus a marker when the
// text carries any other string spelled "canary" (a leaked canary this dataset
// does not know). Callers assert it is empty for the product's bytes and
// non-empty for a planted leak: one scanner for both directions.
func b2D6Hits(text string, dataset []string) []string {
	var hits []string
	for _, canary := range dataset {
		if strings.Contains(text, canary) {
			hits = append(hits, canary)
		}
	}
	if len(hits) == 0 && strings.Contains(strings.ToLower(text), "canary") {
		hits = append(hits, `a string spelled "canary"`)
	}
	return hits
}

// b2RequireNoD6 asserts that none of the labelled surfaces carries a canary, and
// that the scanner itself can see a canary on each surface (a planted leak on
// the same bytes), so an empty result is a reading and not a blind spot.
func b2RequireNoD6(t *testing.T, dataset []string, surfaces map[string][]byte, order []string) {
	t.Helper()
	require.Len(t, surfaces, len(order), "every surface is named once")
	for _, label := range order {
		raw, ok := surfaces[label]
		require.True(t, ok, "surface %q was captured", label)
		require.NotEmpty(t, raw, "%s: the scanned bytes are not empty", label)
		require.Empty(t, b2D6Hits(string(raw), dataset), "%s carries a D6 canary", label)
		require.Equal(t, []string{b1D6Canaries[0]}, b2D6Hits(string(raw)+b1D6Canaries[0], dataset),
			"%s: the same scanner trips on a planted canary", label)
	}
}

// Instrument test: the scanner and the planting, test code only (passes on any
// base). It proves the scan above could see each kind of canary: every B1 and
// per-agent value, the encoded master key, a canary the dataset does not know,
// and a canary that really is on disk in the planted home.
func TestPackagesB2D6ScannerSeesEveryCanary(t *testing.T) {
	api := packageAPI(t)
	dataset := b2PlantD6(t, api.homePath, 3)
	require.Len(t, dataset, len(b1D6Canaries)+len(b1EncodedKeyCanaries)+3*len(b2D6Kinds))
	for _, canary := range dataset {
		require.Equal(t, []string{canary}, b2D6Hits(`{"note":"`+canary+`"}`, dataset), "the scanner sees %q", canary)
	}
	require.Equal(t, []string{`a string spelled "canary"`}, b2D6Hits(`{"note":"Canary_unknown"}`, dataset),
		"a canary the dataset does not know is still a hit")
	require.Empty(t, b2D6Hits(`{"id":"11111111-1111-4111-8111-000000000001","state":"applying"}`, dataset),
		"a record without a canary is clean")
	rawToken, err := os.ReadFile(filepath.Join(api.homePath, "cli.token"))
	require.NoError(t, err)
	require.Equal(t, []string{"CANARY_CLI_TOKEN"}, b2D6Hits(string(rawToken), dataset),
		"a canary that really is on disk in the planted home is found by the same scanner")
}

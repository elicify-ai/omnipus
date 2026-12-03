package gateway

// BASE-T13 — the gateway's one Host implementation never opens config.json
// or credentials.json, and passes credential names only (spec-base.md
// BASE-05, S4). Oracles: S4's Host contract ("RunningConfig never opens
// config.json"; "CredentialNames never reads a value") and BASE-05 (kinds
// touch the install only through Host; the gateway implements it once,
// request and boot).
//
// The instrument is the landed inotify open watcher (the T-5/B1 pattern with
// its planted positive control), driven through the real routes that run the
// Host-backed kinds: the catalog, the review and the export.

import (
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBaseHostOpensNoSecretStoreFiles(t *testing.T) {
	resetBaseGWKinds(t)
	baseGWDep.install("d1", "Dep One", "dep body")
	api := packageAPI(t)
	usePackageSeams(t)

	watched := []string{
		api.homePath + "/config.json",
		api.homePath + "/credentials.json",
	}
	// The files must exist before the watch (the landed pattern: prove the
	// state first, then watch).
	for _, path := range watched {
		if _, err := os.Stat(path); err == nil {
			continue
		}
		require.NoError(t, os.WriteFile(path, []byte("{}\n"), 0o600), "seed %s for the watch", path)
	}
	watch := newOpenWatch(t, watched)

	// The Host-backed surfaces, through the real routes:
	// the catalog (every kind's Catalog(h) runs),
	require.Equal(t, http.StatusOK, callCatalog(t, api).Code, "the catalog answered")
	// the review (the resolver and the kinds' Dependencies/Owned run),
	got := callPackagePlanCreate(t, api, `{"scope":"agents","agent_ids":["`+specSourceID+`"]}`)
	require.Equal(t, http.StatusCreated, got.Code, "the review answered; body=%s", got.Body)
	// and the export (the kinds' Collect runs).
	exported := callPackageExport(t, api, `{"agent_ids":["`+specSourceID+`"]}`)
	require.Equal(t, http.StatusOK, exported.Code, "the export answered; body=%s", exported.Body)

	watch.requireNoOpens(t,
		"BASE-05: the Host-backed kinds never open config.json or credentials.json")
	// Positive control: an open of the watched file IS seen, so the no-open
	// check above is not blind.
	probe, err := os.Open(watched[0])
	require.NoError(t, err)
	require.NoError(t, probe.Close())
	watch.requireProbeSeen(t, "the watch must observe an open of config.json; otherwise the no-open check is blind")
}

func callCatalog(t *testing.T, api *restAPI) packageHTTP {
	t.Helper()
	req := packageAuthRequest(t, http.MethodGet, "/api/v1/packages/catalog", nil)
	return serveRegisteredPackage(t, api, req)
}

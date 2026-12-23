// Independent birth-time probe for the files-search filter tests (16.2
// T-I-04). Windows variant: this probe has no Windows implementation, so it
// answers "this disk keeps no creation dates" — the same answer an
// unsupported disk gives — and the created-date tests take their
// probed-unsupported branch. Compile leg only: the suite's Go leg runs on
// Linux (CI is the authority), so no Windows behaviour is asserted from it.

//go:build windows

package gateway

func probeBirthTime(_ string) bool {
	return false
}

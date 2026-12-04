package gateway

// B5-RM-03 / B5-R5-03 / L-W; CA 78 (both answers) and 80 (cap/full count).
// The real gateway routes, import loop and serialization are under test.
// A file-producing ItemKind fixture isolates the engine-to-wire contract;
// it is NOT evidence that BE5's memory kind calls KeepUnverified.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const b5RollbackWireBytes = "CANARY_B5_WIRE_UNVERIFIED_1094\x00partial\n"

// Files belong to an existing fixture-kind room, never the imported agent's
// newly created folder. Its inverse must keep these uncertain additions.
type b5RollbackWireKind struct {
	*gwLoopKind
	room      string
	paths     []string
	failWrite bool
	writes    int
	undos     int
	reports   []string
}

func (k *b5RollbackWireKind) Write(_ context.Context, h omnpkg.Host, _ *omnpkg.JournalItem, _ omnpkg.PayloadSource) error {
	k.writes++
	k.room = filepath.Join(h.Home(), "fixture-kind", "existing", ".omnipus")
	for _, rel := range k.paths {
		name := filepath.Join(k.room, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, werr := f.Write([]byte(b5RollbackWireBytes))
		if err := errors.Join(werr, f.Sync(), f.Close()); err != nil {
			return err
		}
	}
	if k.failWrite {
		return errors.New("test late apply failure after uncertain files were created")
	}
	return nil
}

func (k *b5RollbackWireKind) Undo(_ context.Context, h omnpkg.Host, _ omnpkg.JournalItem) error {
	k.undos++
	for _, rel := range k.paths {
		if _, err := os.Stat(filepath.Join(k.room, filepath.FromSlash(rel))); err != nil {
			return err
		}
		if err := h.Run().KeepUnverified(rel); err != nil {
			return err
		}
		k.reports = append(k.reports, rel)
	}
	return nil
}

func (k *b5RollbackWireKind) Changed(context.Context, omnpkg.Host, omnpkg.JournalItem) (bool, string, omnpkg.UndoParts, error) {
	return false, "", omnpkg.UndoParts{}, nil
}

func b5RollbackWireRun(t *testing.T, n int, automatic bool) (*loopRun, *b5RollbackWireKind) {
	t.Helper()
	base := newGWLoopKind(packagePhaseLast) // after the actual agent publish; never a first-item refusal
	k := &b5RollbackWireKind{gwLoopKind: base, failWrite: automatic}
	for i := 0; i < n; i++ {
		k.paths = append(k.paths, fmt.Sprintf("memories/.import-wire-%03d.tmp", i))
	}
	r := newLoopRunWith(t, k, base)
	at := time.Now().UTC()
	packageT5.Now = func() time.Time { return at }
	return r, k
}

func b5RollbackWireFiles(t *testing.T, k *b5RollbackWireKind) {
	t.Helper()
	require.Equal(t, 1, k.writes, "the real apply loop invoked the file-producing fixture")
	for _, rel := range k.paths {
		raw, err := os.ReadFile(filepath.Join(k.room, filepath.FromSlash(rel)))
		require.NoError(t, err, "CA 78 / T4: actual file is never removed: %s", rel)
		require.Equal(t, []byte(b5RollbackWireBytes), raw, "file must remain byte-for-byte: %s", rel)
	}
}

func b5RollbackWireList(t *testing.T, doc map[string]any, k *b5RollbackWireKind, answer string) {
	t.Helper()
	list, listOK := doc["leftovers"].([]any)
	count, countOK := doc["leftover_count"].(float64)
	if !listOK || !countOK {
		t.Fatalf("BLOCKED: %s lacks the BE4 leftovers/leftover_count carrier or BE1 response mapping — required by CA 78 / CA 80; leftovers=%#v leftover_count=%#v", answer, doc["leftovers"], doc["leftover_count"])
	}
	require.Equal(t, float64(len(k.paths)), count, "CA 80: full number, including entries beyond 50")
	require.Len(t, list, min(len(k.paths), 50), "CA 80: list cap is exactly 50")
	allowed := make(map[string]bool, len(k.paths))
	for _, rel := range k.paths {
		allowed["unverified_addition:"+loopItemRef+"/"+rel] = true // independent CA 78 wire oracle
	}
	seen := map[string]bool{}
	for _, entry := range list {
		s, ok := entry.(string)
		require.True(t, ok, "leftovers entries are strings, never fake kept-item objects")
		require.True(t, allowed[s], "exact code/ref/room-relative path; no host path: %q", s)
		require.False(t, seen[s], "no duplicate may consume a listed slot: %q", s)
		seen[s] = true
	}
	if len(k.paths) <= 50 {
		require.Len(t, seen, len(allowed), "every path fits, so none may be omitted")
	}
	require.NotContains(t, fmt.Sprint(doc["warnings"]), "unverified_addition", "CA 78: a benign stray is not a warning code")
}

// These are real HTTP automatic rollbacks, not hand-constructed details.
// Raw code import_rolled_back independently proves benign leftovers did not
// turn an otherwise successful reverse pass into rollback_incomplete.
func TestB5RollbackAutomaticAnswerListsUnverified(t *testing.T) {
	for _, n := range []int{1, 49, 50, 51} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			r, k := b5RollbackWireRun(t, n, true)
			got := r.apply(t)
			requirePackageStatus(t, got, http.StatusInternalServerError, omnpkg.CodeImportRolledBack)
			require.Equal(t, 1, k.undos, "real automatic kind undo ran once")
			require.Equal(t, k.paths, k.reports, "all files reached the actual collector")
			b5RollbackWireFiles(t, k)
			details := undoneDetails(t, got)
			require.Equal(t, r.id, details["staging_id"])
			// Check real startup recovery twice even when a completed automatic
			// staging has already been retired. This does not claim an unfinished
			// version-2 item was resumed; that separate obligation stays BLOCKED.
			for start := 1; start <= 2; start++ {
				require.NoError(t, r.api.recoverImportsBeforeRoster(context.Background()))
				b5RollbackWireFiles(t, k)
			}
			b5RollbackWireList(t, details, k, "import_rolled_back details")
		})
	}
}

func b5RollbackPersonRequest(t *testing.T, r *loopRun) packageHTTP {
	t.Helper()
	plain, hash, err := middleware.MintSessionToken()
	require.NoError(t, err)
	r.api.agentLoop.GetConfig().Gateway.Users = []config.UserConfig{{Username: "b5-rollback-person",
		TokenHash: hashBearer(t, packageTestBearer), SessionTokenHash: config.BcryptHash(hash)}}
	chain := buildProductionMiddlewareChain(r.api, packageRouteMux(t, r.api))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/packages/import/"+r.id+"/undo", nil).WithContext(packageCtx(t))
	req.Header.Set("Cookie", "omnipus-session="+plain+"; csrf=b5-rollback-csrf")
	req.Header.Set("X-CSRF-Token", "b5-rollback-csrf")
	w := httptest.NewRecorder()
	chain.ServeHTTP(w, req)
	return packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
}

func TestB5RollbackPersonAnswerListsUnverified(t *testing.T) {
	for _, n := range []int{1, 49, 50, 51} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			r, k := b5RollbackWireRun(t, n, false)
			applied := r.apply(t)
			require.Equal(t, http.StatusOK, applied.Code, "fixture: actual import committed; body=%s", applied.Body)
			require.Equal(t, omnpkg.JournalDone, r.journal(t).State)
			b5RollbackWireFiles(t, k)
			got := b5RollbackPersonRequest(t, r)
			b5RollbackWireFiles(t, k)
			if got.Code == http.StatusNotImplemented && packageErrCode(decodePackageErr(t, got.Body)) == omnpkg.CodeNotBuilt {
				t.Fatal("BLOCKED: person-Undo HTTP handler not implemented; BE4 Undo leftovers/leftover_count carriers also pending — required by CA 78 (2) / CA 80 and B5-R5-03; got HTTP 501 not_built, want HTTP 200 with named leftovers and complete undo")
			}
			require.Equal(t, http.StatusOK, got.Code, "CA 78: benign leftovers never make person Undo incomplete; body=%s", got.Body)
			require.Equal(t, 1, k.undos)
			require.Equal(t, k.paths, k.reports)
			var result gen.PackageImportUndoResult
			require.NoError(t, json.Unmarshal(got.Body, &result))
			require.Equal(t, r.id, result.StagingId)
			require.NotNil(t, result.KeptItems)
			require.Empty(t, result.KeptItems, "CA 78: stray file is not a fake kept-item row")
			var refs []string
			for _, row := range result.RemovedItems {
				refs = append(refs, row.Ref)
			}
			require.Equal(t, []string{loopItemRef, loopAgentRef}, refs, "actual phase-60 item and agent are undone, newest first")
			j := r.journal(t)
			require.Equal(t, omnpkg.JournalRolledBack, j.State, "not rollback_incomplete")
			require.Equal(t, omnpkg.UndoPerson, j.UndoPolicy)
			var doc map[string]any
			require.NoError(t, json.Unmarshal(got.Body, &doc))
			b5RollbackWireList(t, doc, k, "person Undo answer")
			for start := 1; start <= 2; start++ {
				require.NoError(t, r.api.recoverImportsBeforeRoster(context.Background()))
				b5RollbackWireFiles(t, k)
				j = r.journal(t)
				require.Equal(t, omnpkg.JournalRolledBack, j.State)
				require.Equal(t, []string(k.paths), j.Items[0].Unverified, "journal round-trip retains every listed file")
			}
		})
	}
}

// Compile-safe contract obligations while BE4 has not regenerated the
// carriers. Reflection reads the REAL generated type; no parallel wire type
// or synthetic successful response is introduced.
func TestB5RollbackAnswerContractsHaveLeftovers(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeOf(gen.PackageImportUndoneDetails{}), reflect.TypeOf(gen.PackageImportUndoResult{})} {
		t.Run(typ.Name(), func(t *testing.T) {
			control, ok := typ.FieldByName("StagingId")
			require.True(t, ok, "instrument: finds a known generated wire field")
			require.Equal(t, "staging_id", strings.Split(control.Tag.Get("json"), ",")[0])
			for _, field := range []struct{ goName, jsonName string }{{"Leftovers", "leftovers"}, {"LeftoverCount", "leftover_count"}} {
				f, ok := typ.FieldByName(field.goName)
				if !ok {
					t.Fatalf("BLOCKED: BE4 generated %s lacks %s carrier — required by CA 78 / CA 80; no hand-written wire type may stand in for it", typ.Name(), field.jsonName)
				}
				require.Equal(t, field.jsonName, strings.Split(f.Tag.Get("json"), ",")[0])
			}
		})
	}
}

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

// Journal order is not a wire contract. Select the one fixture item by ref.
func b5RollbackWireJournalItem(t *testing.T, j omnpkg.JournalFile) omnpkg.JournalItem {
	t.Helper()
	var matches []omnpkg.JournalItem
	for _, it := range j.Items {
		if it.Ref == loopItemRef {
			matches = append(matches, it)
		}
	}
	require.Len(t, matches, 1, "fixture item must be uniquely identified by its ref")
	return matches[0]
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
			require.NotNil(t, result.KeptItems, "PackageImportUndoResult: kept_items is a required array, not null")
			require.Empty(t, result.KeptItems, "CA 78: stray file is not a fake kept-item row")
			var refs []string
			for _, row := range result.RemovedItems {
				refs = append(refs, row.Ref)
			}
			// PackageImportUndoResult.removed_items + CA 89 pin newest first;
			// base S9/J2 puts this phase-60 fixture after the phase-40 agent.
			require.Equal(t, []string{loopItemRef, loopAgentRef}, refs, "CA 89 / S9 J2: actual phase-60 item before phase-40 agent, newest first")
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
				item := b5RollbackWireJournalItem(t, j)
				require.Equal(t, k.paths, item.Unverified, "journal round-trip retains every listed file on the exact fixture ref")
			}
		})
	}
}

// Optional generated carriers may use one pointer; the wire value must
// still be exactly a list of strings or an integer (CA 78 / CA 80).
func b5RollbackCarrierType(typ reflect.Type, name string) bool {
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if name == "leftovers" {
		return typ.Kind() == reflect.Slice && typ.Elem().Kind() == reflect.String
	}
	if name == "leftover_count" {
		switch typ.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return true
		}
	}
	return false
}

// Compile-safe contract obligations while BE4 has not regenerated the
// carriers. Reflection reads the REAL generated type; no parallel wire type
// or synthetic successful response is introduced.
func TestB5RollbackAnswerContractsHaveLeftovers(t *testing.T) {
	t.Run("type_instrument", func(t *testing.T) {
		for _, typ := range []reflect.Type{reflect.TypeOf([]string{}), reflect.TypeOf((*[]string)(nil))} {
			require.True(t, b5RollbackCarrierType(typ, "leftovers"), "instrument accepts string-list carrier: %s", typ)
		}
		for _, typ := range []reflect.Type{reflect.TypeOf(""), reflect.TypeOf([]int{}), reflect.TypeOf([1]string{}), reflect.TypeOf((**[]string)(nil))} {
			require.False(t, b5RollbackCarrierType(typ, "leftovers"), "instrument rejects non-string-list carrier: %s", typ)
		}
		for _, typ := range []reflect.Type{reflect.TypeOf(int(0)), reflect.TypeOf((*int64)(nil))} {
			require.True(t, b5RollbackCarrierType(typ, "leftover_count"), "instrument accepts integer carrier: %s", typ)
		}
		for _, typ := range []reflect.Type{reflect.TypeOf(""), reflect.TypeOf(false), reflect.TypeOf(float64(0)), reflect.TypeOf((*float64)(nil))} {
			require.False(t, b5RollbackCarrierType(typ, "leftover_count"), "instrument rejects non-integer carrier: %s", typ)
		}
	})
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
				require.True(t, b5RollbackCarrierType(f.Type, field.jsonName), "CA 78 / CA 80: %s.%s must be a string list or integer respectively, got %s", typ.Name(), field.goName, f.Type)
			}
		})
	}
}

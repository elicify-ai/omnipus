package gateway

// Ruling 136 (#1094): fill the POST plan-binding gaps from BASE-24,
// spec-base frozen errors, LJ-33 and B7A-10/B7-T17. All expected refusals
// are specification-derived. No implementation mutation runs in this author
// pack; passing-at-once rows need independent different-model CHECK.

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Record opens across all existing home directories, not merely file changes.
// This observes IN_OPEN and the disk-space edge below, not arbitrary metadata
// syscalls. The existing non-Linux watcher is a no-op, so it must not emit a
// false green for this row on another platform.
func planIDGapOpenWatch(t *testing.T, home string) *openWatch {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Fatal("BLOCKED: filesystem-open observer not implemented on this platform — required by LJ-33 no-disk-access evidence")
	}
	var dirs []string
	require.NoError(t, filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, path)
		}
		return nil
	}))
	require.NotEmpty(t, dirs, "the open observer must have real directories to watch")
	return newOpenWatch(t, dirs)
}

func TestPackagesExportPlanIDGaps_MalformedRefusesBeforeExportDiskAccess(t *testing.T) {
	for _, id := range []string{"not-a-uuid", "483920a8-6074-47e1-a59f-59b82e7997cz", ""} {
		t.Run("malformed_"+id, func(t *testing.T) {
			api := packageAPI(t)
			b1SeedMainWriter(t, api, specSourceID, "Writer")
			selection := `{"scope":"agents","agent_ids":["` + specSourceID + `"]}`
			plan, _ := reviewCreate(t, api, selection)
			before, paths := snapshotHome(t, api.homePath), reviewListing(t, api.homePath)
			auditBefore := planIDAuditText(t, api.homePath)
			watch := planIDGapOpenWatch(t, api.homePath)
			_, err := os.ReadFile(filepath.Join(api.homePath, "entities", "agents", specSourceID+".json"))
			require.NoError(t, err)
			watch.requireProbeSeen(t, "positive control: the observer sees a real agent-record open")
			var diskCalls atomic.Int64
			t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) {
				diskCalls.Add(1)
				return 1 << 40, nil // Ample synthetic free space, as in the ledger fixtures.
			}))

			got := callPackageExport(t, api, planIDBody(t, selection, id))
			watch.requireNoOpens(t, "LJ-33: malformed plan_id is refused before opening anything under home")
			require.Equal(t, int64(0), diskCalls.Load(), "LJ-33: malformed plan_id never reaches a disk-space probe")
			require.Equal(t, auditBefore, planIDAuditText(t, api.homePath), "malformed ID writes no audit entry")
			require.Equal(t, before, snapshotHome(t, api.homePath))
			require.Equal(t, paths, reviewListing(t, api.homePath))
			// These reads are outside the observation interval. Drain them, then
			// prove a genuine export reaches both instruments on this same API.
			_ = b1OpenWatchDrain(t, watch)
			valid := callPackageExport(t, api, planIDBody(t, selection, plan.PlanId.String()))
			planIDRequireDownload(t, valid, plan.FileName)
			require.Positive(t, b1OpenWatchDrain(t, watch), "a real export opens captured files")
			require.Positive(t, diskCalls.Load(), "a real export reaches the free-space edge")
			manifest, files := decodePackageBytes(t, valid.Body)
			require.Equal(t, map[string]any{"agent": float64(1)}, manifest["counts"])
			require.Equal(t, d1Body(2000), files[agentSoulPath(specSourceID)])
			planIDRequireAudit(t, api, valid, plan.PlanId.String())
			planIDRequireStale(t, got)
		})
	}
}

// Cookie auth is real: never use the shared environment bearer as two sessions.
func planIDGapSessionPost(t *testing.T, chain http.Handler, cookie, path, body string) packageHTTP {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(packageCtx(t))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: cookie})
	req.AddCookie(&http.Cookie{Name: "csrf", Value: "plan-id-gaps-csrf"})
	req.Header.Set("X-Csrf-Token", "plan-id-gaps-csrf")
	w := newPackageDeadlineRecorder()
	chain.ServeHTTP(w, req)
	return packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
}

func TestPackagesExportPlanIDGaps_OnlyCreatingSessionMayExport(t *testing.T) {
	clk := newB1Clock()
	b1UseClock(t, clk)
	api := packageAPI(t)
	b1SeedMainWriter(t, api, specSourceID, "Writer")
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	cookies := make([]string, 0, 2)
	cfg := api.agentLoop.GetConfig()
	cfg.Gateway.DevModeBypass = false
	cfg.Gateway.Users = nil
	// FR-100 seeding (spec line 287, P3-B ruling 1): each sign-in lives in
	// browser_sessions.json under the api's home; each cookie is
	// "<id>.<secret>" (FR-077). The old single-slot session_token_hash
	// seeding is removed (spec line 289).
	seeded := laneCSeedStoreUsers(t, api.homePath, "plan-session-a", "plan-session-b")
	for _, username := range []string{"plan-session-a", "plan-session-b"} {
		cookies = append(cookies, seeded[username])
		cfg.Gateway.Users = append(cfg.Gateway.Users, config.UserConfig{
			Username: username,
		})
	}
	require.NotEqual(t, cookies[0], cookies[1], "two independently minted sessions, not two copies of one bearer")
	chain := buildProductionMiddlewareChain(api, packageRouteMux(t, api))
	selection := `{"scope":"agents","agent_ids":["` + specSourceID + `"]}`
	create := planIDGapSessionPost(t, chain, cookies[0], "/api/v1/packages/export/plan", selection)
	require.Equal(t, http.StatusCreated, create.Code, "session A creates a real review; body=%s", create.Body)
	var plan gen.PackageExportPlan
	require.NoError(t, json.Unmarshal(create.Body, &plan))
	body := planIDBody(t, selection, plan.PlanId.String())
	// B can itself create a review: its refusal below must not be a failed
	// sign-in or a cross-site gate. Both have the same valid selection.
	bCreate := planIDGapSessionPost(t, chain, cookies[1], "/api/v1/packages/export/plan", selection)
	require.Equal(t, http.StatusCreated, bCreate.Code, "session B is authenticated; body=%s", bCreate.Body)
	auditBefore := planIDAuditText(t, api.homePath)
	t.Run("session_B_cannot_use_A_plan", func(t *testing.T) {
		got := planIDGapSessionPost(t, chain, cookies[1], "/api/v1/packages/export", body)
		assert.Equal(t, http.StatusConflict, got.Code, "a different session gets plan_stale, never a download")
		assert.Equal(t, "", got.Hdr.Get("Content-Disposition"))
		assert.NotContains(t, got.Hdr.Get("Content-Type"), "octet-stream")
		assert.Equal(t, auditBefore, planIDAuditText(t, api.homePath), "the session refusal writes no export audit")
		if got.Code == http.StatusConflict {
			planIDRequireStale(t, got)
		}
	})
	t.Run("session_A_downloads_same_plan_after_B_attempt", func(t *testing.T) {
		before := planIDAuditText(t, api.homePath)
		got := planIDGapSessionPost(t, chain, cookies[0], "/api/v1/packages/export", body)
		planIDRequireDownload(t, got, plan.FileName)
		manifest, files := decodePackageBytes(t, got.Body)
		require.Equal(t, map[string]any{"agent": float64(1)}, manifest["counts"])
		require.Equal(t, d1Body(2000), files[agentSoulPath(specSourceID)])
		after := planIDAuditText(t, api.homePath)
		require.True(t, strings.HasPrefix(after, before), "audit remains append-only")
		lines := strings.Split(strings.TrimSpace(strings.TrimPrefix(after, before)), "\n")
		require.Len(t, lines, 1, "A's call appends exactly one entry, independently of B's result")
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(lines[0]), &entry))
		require.Equal(t, map[string]any{"operation": "export", "plan_id": plan.PlanId.String(), "package_sha256": sha256hex(got.Body)}, entry["details"])
	})
}

// The decoded control bundle is input data, not an expected digest. Expected
// relationships (owner/omission matters; time/content does not) come from DLJ-4.
// Use the test-owned tar decoder, never the product's package reader.
func planIDGapCapturedShape(t *testing.T, raw []byte) omnpkg.PlanShape {
	t.Helper()
	m, _ := decodePackageBytes(t, raw)
	data, err := json.Marshal(m)
	require.NoError(t, err)
	var manifest omnpkg.Manifest
	require.NoError(t, json.Unmarshal(data, &manifest))
	var shape omnpkg.PlanShape
	for _, e := range manifest.Elements {
		shape.Elements = append(shape.Elements, omnpkg.ShapeElement{Type: e.Type, SourceID: e.SourceID, Owner: e.Owner, Requires: e.Requires})
	}
	for _, row := range manifest.LeftOut {
		shape.LeftOut = append(shape.LeftOut, omnpkg.ShapeLeftOut{Type: row.Type, Reason: row.Reason, SourceID: row.SourceID, Items: row.Items})
	}
	for _, n := range manifest.NeedsSecrets {
		shape.NeedsSecrets = append(shape.NeedsSecrets, omnpkg.ShapeSecret{Name: n.Name, Kind: n.Kind, UsedBy: n.UsedBy})
	}
	return shape
}

func TestPackagesExportPlanIDGaps_OwnerOnlyDifferenceIsStale(t *testing.T) {
	clk := newB1Clock()
	b1UseClock(t, clk)
	api := reviewFixture(t, true)
	plan, _ := reviewCreate(t, api, reviewMixed)
	control := callPackageExport(t, api, planIDBody(t, reviewMixed, plan.PlanId.String()))
	planIDRequireDownload(t, control, plan.FileName)
	current := planIDGapCapturedShape(t, control.Body)
	held, ok := api.loadPackagePlan(plan.PlanId.String())
	require.True(t, ok)
	require.Equal(t, held.digest, omnpkg.ShapeDigest(current), "control capture reconstructs the held shape")

	// Owned IDs include their workspace today, so a filesystem move would
	// also change refs. Seed the held-review input with ONE owner difference
	// to isolate the promised owner dimension. No capture/digest/handler is
	// mocked and no implementation is mutated. This is a held-shape fixture,
	// not evidence of a user-facing operation that reassigns an owned ref.
	reviewed := current
	reviewed.Elements = append([]omnpkg.ShapeElement(nil), current.Elements...)
	changed := 0
	for i := range reviewed.Elements {
		e := &reviewed.Elements[i]
		if e.Type == "work_files" {
			require.Equal(t, reviewWS+"/work", e.SourceID)
			require.Equal(t, "workspace:"+reviewWS, e.Owner)
			e.Owner = "workspace:other-reviewed-owner"
			changed++
		}
	}
	require.Equal(t, 1, changed, "only the work-files owner differs")
	require.Equal(t, current.LeftOut, reviewed.LeftOut)
	require.Equal(t, current.NeedsSecrets, reviewed.NeedsSecrets)
	held.digest = omnpkg.ShapeDigest(reviewed)
	require.NotEqual(t, omnpkg.ShapeDigest(current), held.digest, "B7-T17: owner alone must affect the digest")
	api.storePackagePlan(held)
	require.True(t, clk.Now().Before(plan.ExpiresAt), "no expiry can explain this refusal")
	before, auditBefore := snapshotHome(t, api.homePath), planIDAuditText(t, api.homePath)
	got := callPackageExport(t, api, planIDBody(t, reviewMixed, plan.PlanId.String()))
	planIDRequireStale(t, got)
	planIDRequireCaptureNoProductWrites(t, api, before)
	require.Equal(t, auditBefore, planIDAuditText(t, api.homePath))
}

func TestPackagesExportPlanIDGaps_LeftOutOnlyDifferenceIsStale(t *testing.T) {
	clk := newB1Clock()
	b1UseClock(t, clk)
	api := reviewFixture(t, true)
	plan, _ := reviewCreate(t, api, reviewMixed)
	body := planIDBody(t, reviewMixed, plan.PlanId.String())
	control := callPackageExport(t, api, body)
	planIDRequireDownload(t, control, plan.FileName)
	beforeShape := planIDGapCapturedShape(t, control.Body)
	// B7-S-37: a new link is omitted, never followed. Existing note bytes,
	// included refs/owners/edges and secret names are untouched.
	work := workspace.WorkDir(api.homePath, reviewWS)
	require.NoError(t, os.Symlink(filepath.Join(work, "note.txt"), filepath.Join(work, "later-link")))
	fresh, _ := reviewCreate(t, api, reviewMixed)
	freshExport := callPackageExport(t, api, planIDBody(t, reviewMixed, fresh.PlanId.String()))
	planIDRequireDownload(t, freshExport, fresh.FileName)
	afterShape := planIDGapCapturedShape(t, freshExport.Body)
	require.Equal(t, beforeShape.Elements, afterShape.Elements, "no included ref, owner or requires changed")
	require.Equal(t, beforeShape.NeedsSecrets, afterShape.NeedsSecrets, "no secret requirement changed")
	wantLeftOut := append([]omnpkg.ShapeLeftOut(nil), beforeShape.LeftOut...)
	wantLeftOut = append(wantLeftOut, omnpkg.ShapeLeftOut{Type: "work_files", Reason: "link", Items: []string{"later-link"}})
	require.ElementsMatch(t, wantLeftOut, afterShape.LeftOut, "the only added shape row is the spec's omitted link")
	oldHeld, ok := api.loadPackagePlan(plan.PlanId.String())
	require.True(t, ok)
	freshHeld, ok := api.loadPackagePlan(fresh.PlanId.String())
	require.True(t, ok)
	require.NotEqual(t, oldHeld.digest, freshHeld.digest, "B7A-10: changed left-out alone changes the captured digest")
	require.Equal(t, plan.CreatedAt, clk.Now())
	require.Equal(t, plan.ExpiresAt, fresh.ExpiresAt, "age and expiry are identical")
	before, auditBefore := snapshotHome(t, api.homePath), planIDAuditText(t, api.homePath)
	got := callPackageExport(t, api, body)
	planIDRequireStale(t, got)
	planIDRequireCaptureNoProductWrites(t, api, before)
	require.Equal(t, auditBefore, planIDAuditText(t, api.homePath))
}

func TestPackagesExportPlanIDGaps_DigestMismatchWithoutExpiryIsStale(t *testing.T) {
	clk := newB1Clock()
	b1UseClock(t, clk)
	api := planIDFixture(t)
	plan, _ := reviewCreate(t, api, reviewAgents)
	body := planIDBody(t, reviewAgents, plan.PlanId.String())
	control := callPackageExport(t, api, body)
	planIDRequireDownload(t, control, plan.FileName)
	planIDAddDependency(t, api)
	fresh, _ := reviewCreate(t, api, reviewAgents)
	oldHeld, ok := api.loadPackagePlan(plan.PlanId.String())
	require.True(t, ok, "the old plan is still live")
	freshHeld, ok := api.loadPackagePlan(fresh.PlanId.String())
	require.True(t, ok)
	require.Equal(t, plan.CreatedAt, clk.Now(), "no elapsed time, sleep or expiry in this case")
	require.Equal(t, plan.ExpiresAt, fresh.ExpiresAt)
	require.True(t, clk.Now().Before(plan.ExpiresAt))
	require.NotEqual(t, oldHeld.digest, freshHeld.digest, "only the captured shape binding differs")
	require.ElementsMatch(t, []string{"agent:" + reviewAlphaID, "agent:" + reviewZuluID, "skill:" + reviewSkill, "connector:" + reviewServer, "connector:" + planIDLateServer}, reviewRefs(fresh))
	before, auditBefore := snapshotHome(t, api.homePath), planIDAuditText(t, api.homePath)
	got := callPackageExport(t, api, body)
	planIDRequireStale(t, got)
	planIDRequireCaptureNoProductWrites(t, api, before)
	require.Equal(t, auditBefore, planIDAuditText(t, api.homePath))
}

func TestPackagesExportPlanIDGaps_ExpiryWithoutDigestChangeIsStale(t *testing.T) {
	clk := newB1Clock()
	b1UseClock(t, clk)
	api := packageAPI(t)
	b1SeedMainWriter(t, api, specSourceID, "Writer")
	selection := `{"scope":"agents","agent_ids":["` + specSourceID + `"]}`
	plan, _ := reviewCreate(t, api, selection)
	held, ok := api.loadPackagePlan(plan.PlanId.String())
	require.True(t, ok)
	require.Equal(t, plan.CreatedAt.Add(30*time.Minute), plan.ExpiresAt, "contract lifetime")
	body := planIDBody(t, selection, plan.PlanId.String())
	t.Run("before_expiry_same_capture_downloads", func(t *testing.T) {
		clk.Set(plan.ExpiresAt.Add(-time.Nanosecond))
		got := callPackageExport(t, api, body)
		planIDRequireDownload(t, got, plan.FileName)
		require.Equal(t, held.digest, omnpkg.ShapeDigest(planIDGapCapturedShape(t, got.Body)))
		planIDRequireAudit(t, api, got, plan.PlanId.String())
	})
	t.Run("after_expiry_unchanged_capture_refuses", func(t *testing.T) {
		// Deliberately omit exactly-at-expiry here: the schema's explicit
		// before boundary describes review readability. This row isolates
		// an unquestionably expired POST, not that extra boundary claim.
		clk.Set(plan.ExpiresAt.Add(time.Nanosecond))
		fresh, _ := reviewCreate(t, api, selection)
		freshHeld, found := api.loadPackagePlan(fresh.PlanId.String())
		require.True(t, found)
		require.Equal(t, held.digest, freshHeld.digest, "capture/selection unchanged; only the old plan expired")
		require.True(t, clk.Now().After(plan.ExpiresAt))
		before, paths := snapshotHome(t, api.homePath), reviewListing(t, api.homePath)
		auditBefore := planIDAuditText(t, api.homePath)
		got := callPackageExport(t, api, body)
		planIDRequireStale(t, got)
		require.Equal(t, before, snapshotHome(t, api.homePath))
		require.Equal(t, paths, reviewListing(t, api.homePath))
		require.Equal(t, auditBefore, planIDAuditText(t, api.homePath))
	})
}

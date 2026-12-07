// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Q12 (CA 7 Dec 2026): executable replacements for the named BLOCKED rows.
// Oracles were derived in r69/PLAN-before-edits.md from signed-in-browsers-spec.md.
// Only the clock, bcrypt counter and explicit file/registry hooks are controlled;
// routes, authentication, session state, preview grants and audit writes are real.

import (
	"encoding/json"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// bsQ12Clock changes sign-in time without a race with the real expiry sweeper.
// It does not change the preview token's wall clock or extend its lifetime.
type bsQ12Clock struct{ nanos atomic.Int64 }

func bsQ12NewClock(t *testing.T, at time.Time) *bsQ12Clock {
	t.Helper()
	c := &bsQ12Clock{}
	c.set(at)
	t.Cleanup(middleware.SetBrowserSessionClockForTest(c.now))
	return c
}

func (c *bsQ12Clock) now() time.Time   { return time.Unix(0, c.nanos.Load()).UTC() }
func (c *bsQ12Clock) set(at time.Time) { c.nanos.Store(at.UnixNano()) }

// bsQ12AuditExpiry deliberately has NO socket: FR-088 requires the expiry
// audit for a sign-in, not only for a sign-in with an open connection.
func bsQ12AuditExpiry(t *testing.T) {
	issued := time.Now().UTC().Truncate(time.Second)
	clock := bsQ12NewClock(t, issued)
	f, auditDir := newBSFixtureWithAuditor(t)
	b := f.login(bsSafariUA)
	id := bsSessionID(b.Session)
	requireAuditEvents(t, auditDir, []struct{ event, cause string }{
		{event: "browser_sign_in.created"},
	}, b.Session)

	clock.set(issued.Add(24 * time.Hour)) // D-6: expired AT the boundary
	f.api.browserSessions().SweepExpired()
	bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, b, "", nil, false),
		"FR-079: the sign-in is expired at 24 h")
	want := []struct{ event, cause string }{
		{event: "browser_sign_in.created"},
		{event: "browser_sign_in.ended", cause: "expiry"},
	}
	requireAuditEvents(t, auditDir, want, b.Session, bsSafariUA)
	rows := bsAuditEvents(t, auditDir)
	for _, row := range rows {
		details, ok := row["details"].(map[string]any)
		require.True(t, ok, "FR-088: event details are an object")
		require.Equal(t, id, details["sign_in_id"], "the event names this expired id")
	}
	// Repeated expiry checks/requests must not duplicate the ended event.
	f.api.browserSessions().SweepExpired()
	bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, b, "", nil, false), "still expired")
	requireAuditEvents(t, auditDir, want, b.Session, bsSafariUA)
}

// bsQ12EqualUseTie is D-5 row 5: only the two oldest uses are equal; their
// different issue times, not id ordering or a later use, select the victim.
func bsQ12EqualUseTie(t *testing.T) {
	issued := time.Now().UTC().Truncate(time.Second)
	clock := bsQ12NewClock(t, issued)
	f := newBSFixture(t)
	jars := make([]*bsJar, 10)
	for i := range jars {
		clock.set(issued.Add(time.Duration(i) * time.Minute))
		jars[i] = f.login("")
	}
	tied := issued.Add(2 * time.Hour)
	clock.set(tied)
	for _, jar := range jars[:2] {
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jar, "", nil, false), "equal oldest use")
	}
	for i := 2; i < len(jars); i++ {
		clock.set(tied.Add(time.Duration(i) * time.Minute))
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jars[i], "", nil, false), "later use")
	}
	for _, jar := range jars[:2] {
		last, ok := f.api.browserSessions().LastUse(bsSessionID(jar.Session))
		require.True(t, ok, "instrument: both tied uses were recorded")
		require.True(t, last.Equal(tied), "instrument: the two oldest uses are exactly equal")
	}
	clock.set(issued.Add(3 * time.Hour))
	eleventh := f.login("")
	bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jars[0], "", nil, false),
		"D-5 row 5: the earlier-signed-in member of the oldest-use tie is ended")
	wantIDs := []string{bsSessionID(eleventh.Session)}
	for _, jar := range jars[1:] {
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, jar, "", nil, false), "tie survivor")
		wantIDs = append(wantIDs, bsSessionID(jar.Session))
	}
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, eleventh, "", nil, false), "eleventh")
	require.ElementsMatch(t, wantIDs, bsDiskIDs(t, f.home), "exactly the ten surviving ids are saved")
	require.ElementsMatch(t, wantIDs, bsListIDs(t, f, eleventh), "exactly the ten survivors are listed")
}

// bsQ12PreviewExpiry uses a socketless B and a younger A. Minting immediately
// before B's 24-hour boundary keeps the preview token's own TTL from explaining
// B's refusal; only the sign-in clock advances. FR-092 / preview outline expiry.
func bsQ12PreviewExpiry(t *testing.T) {
	issued := time.Now().UTC().Truncate(time.Second)
	clock := bsQ12NewClock(t, issued)
	f := newBSFixture(t)
	b := f.login(bsChromeUA)
	clock.set(issued.Add(time.Hour))
	a := f.login(bsSafariUA)
	rec := f.do(http.MethodPost, "/api/v1/workspaces", a, `{"name":"Q12 preview expiry"}`, nil, true)
	require.Equal(t, http.StatusCreated, rec.Code, "createWorkspace contract: 201; body=%s", rec.Body.String())
	var workspaceBody map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &workspaceBody))
	wsID, ok := workspaceBody["id"].(string)
	require.True(t, ok, "the workspace response carries its id")
	require.NotEmpty(t, wsID)

	clock.set(issued.Add(24*time.Hour - time.Nanosecond))
	bToken := bsMintLibraryPreview(t, f, b, wsID, "b-before-expiry")
	aToken := bsMintLibraryPreview(t, f, a, wsID, "a-still-live")
	require.Equal(t, http.StatusOK, bsLibraryServeStatus(f, bToken), "instrument: B's link serves before expiry")
	require.Equal(t, http.StatusOK, bsLibraryServeStatus(f, aToken), "instrument: A's link serves before expiry")
	unknown := bsLibraryServeStatus(f, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
	require.NotEqual(t, http.StatusOK, unknown, "instrument: the unknown link is refused")

	clock.set(issued.Add(24 * time.Hour))
	f.api.browserSessions().SweepExpired()
	bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, b, "", nil, false), "B is expired")
	require.Equal(t, unknown, bsLibraryServeStatus(f, bToken),
		"FR-092: an expired sign-in's link is refused exactly like an unknown token")
	require.Equal(t, http.StatusOK, bsLibraryServeStatus(f, aToken), "younger A's preview still serves")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, a, "", nil, false), "younger A remains signed in")
}

// bsQ12PasswordWriteFailure pins the failure variant of the password-change
// scenario (FR-083/099): only the sign-in file fails; the password still changes.
func bsQ12PasswordWriteFailure(t *testing.T) {
	t.Cleanup(config.SetEdition(config.EditionCore))
	f := newBSFixture(t)
	a := f.login(bsChromeUA)
	b := f.login(bsSafariUA)
	script := f.login("")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false),
		"instrument: the script token works before the change")
	before, err := os.ReadFile(bsSessionsPath(f.home))
	require.NoError(t, err)
	restore := middleware.SetBrowserSessionWriteFailureForTest(true)
	t.Cleanup(restore)
	newPassword := "BS-NewPassw0rd-2"
	rec := f.do(http.MethodPost, "/api/v1/auth/change-password", a,
		`{"current_password":"`+bsPassword+`","new_password":"`+newPassword+`"}`, nil, true)
	require.Equal(t, http.StatusOK, rec.Code, "the password changes despite a failed sign-in-file write: %s", rec.Body.String())
	require.Equal(t, []middleware.BrowserSessionWriteAttempt{{Failed: true}}, middleware.BrowserSessionWriteAttemptsForTest(),
		"FR-099 instrument: the one attempted sign-in-file write really failed")
	after, err := os.ReadFile(bsSessionsPath(f.home))
	require.NoError(t, err)
	require.Equal(t, before, after, "the failed write leaves the saved sign-ins untouched (accepted restart risk)")
	for _, jar := range []*bsJar{a, b, script} {
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jar, "", nil, false), "every old browser is ended in memory")
	}
	bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false), "the old app token is cleared")
	oldLogin := f.tryLogin(bsUsername, bsPassword, "")
	require.Equal(t, http.StatusUnauthorized, oldLogin.Code, "the old password is no longer accepted")

	restore() // the next successful sign-in writes the current, ended-in-memory set
	login := f.tryLogin(bsUsername, newPassword, "")
	require.Equal(t, http.StatusOK, login.Code, "the new password signs in: %s", login.Body.String())
	fresh := bsJarFromResponse(t, login)
	wantIDs := []string{bsSessionID(fresh.Session)}
	require.Equal(t, wantIDs, bsDiskIDs(t, f.home), "the next successful write saves all earlier removals")
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, fresh, "", nil, false), "the fresh browser")
	for _, jar := range []*bsJar{a, b, script} {
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jar, "", nil, false), "the old browser stays ended after a later write")
	}
}

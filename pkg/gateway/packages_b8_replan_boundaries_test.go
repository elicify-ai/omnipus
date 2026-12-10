package gateway

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// CA151 Q3 / DLJ-9: the registered replan route has the review's literal
// ten-minute ceiling, not the apply ceiling. Use real cookie auth and CSRF,
// no packageCtx (its 30-second limit would mask the route being tested).
func TestB8Replan_ReviewCeilingTenMinutes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		delay  time.Duration
		status int
	}{
		{"one_nanosecond_before", 10*time.Minute - time.Nanosecond, http.StatusOK},
		{"at_ceiling", 10 * time.Minute, http.StatusInternalServerError},
		{"one_nanosecond_after", 10*time.Minute + time.Nanosecond, http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			wallStart := time.Now()
			synctest.Test(t, func(t *testing.T) {
				w := newPinRouteRecorder()
				start := time.Now()
				previous := packageT5.Now
				defer func() { packageT5.Now = previous }()
				delayed := false
				packageT5.Now = func() time.Time {
					if !delayed {
						delayed = true
						require.Positive(t, w.writes.Load(), "clock edge must follow the actual long-operation wrapper")
						time.Sleep(tc.delay)
						synctest.Wait()
					}
					return wallStart.Add(time.Since(start))
				}
				r := httptest.NewRequest(http.MethodPost, "/api/v1/packages/import/"+f.id+"/preview", bytes.NewBufferString(`{"mode":"new"}`)).WithContext(context.Background())
				r.Header.Set("Content-Type", "application/json")
				r.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: f.first})
				r.AddCookie(&http.Cookie{Name: "csrf", Value: "b8-replan-clock"})
				r.Header.Set("X-Csrf-Token", "b8-replan-clock")
				f.chain.ServeHTTP(w, r)
				require.True(t, delayed, "registered signed-in replan reached the clock, not an auth refusal")
				require.Equal(t, tc.delay, time.Since(start), "virtual-clock boundary is exact")
				require.Equal(t, int32(0), w.reads.Load(), "replan is not a rolling upload")
				require.Equal(t, tc.status, w.Code, "CA151 Q3; body=%s", w.Body.String())
				if tc.status == http.StatusInternalServerError {
					require.JSONEq(t, `{"error":"internal server error"}`, w.Body.String(), "expired context, not deadline-setup refusal")
				}
			})
		})
	}
}

// CA151 Q4: Sweep runs before checking readiness. The actual expired folder
// must disappear; a 404 alone could be produced without doing the maintenance.
// The only swept data is the API fixture's synthetic upload, never evidence.
func TestB8Replan_SweepsExpiredStagingBeforeReadiness(t *testing.T) {
	for _, tc := range []struct {
		name    string
		age     time.Duration
		expired bool
	}{
		{"one_nanosecond_before", 30*time.Minute - time.Nanosecond, false},
		{"at_expiry", 30 * time.Minute, true},
		{"one_nanosecond_after", 30*time.Minute + time.Nanosecond, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			readyAt := time.Now().UTC()
			now := readyAt
			packageT5.Now = func() time.Time { return now }
			b8UploadBundle(t, f, validMainPackage(t))
			reg := f.api.packageRegistry()
			dir, err := reg.Dir(f.id)
			require.NoError(t, err)
			require.DirExists(t, dir, "instrument: upload really created the folder that Sweep must inspect")
			now = readyAt.Add(tc.age)
			got := b8Replan(t, f, f.first, "new", nil)
			if !tc.expired {
				require.Equal(t, http.StatusOK, got.Code, "before expiry is still usable; body=%s", got.Body)
				require.DirExists(t, dir)
				state, stateErr := reg.State(f.id)
				require.NoError(t, stateErr)
				require.Equal(t, omnpkg.StagingReady, state)
				return
			}
			requirePackageStatus(t, got, http.StatusNotFound, "staging_not_found")
			_, err = os.Stat(dir)
			require.ErrorIs(t, err, os.ErrNotExist, "Sweep actually removed the expired synthetic staging before answering")
			_, err = reg.State(f.id)
			var pe *omnpkg.PackageError
			require.ErrorAs(t, err, &pe)
			require.Equal(t, "staging_not_found", pe.Code, "expired registry entry is gone too")
		})
	}
}

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// bsQ12PasswordRace uses two existing seams together (CA 7 Dec 11:36Z):
// the first operation is held INSIDE its real file write, while the lock hook
// proves the contender reached the same registry lock before it is released.
// This fits both C-1 item 2 interleavings without sleeps or a mock mutex.
func bsQ12PasswordRace(t *testing.T) {
	for _, signInFirst := range []bool{true, false} {
		name := "password change first"
		if signInFirst {
			name = "C sign-in first"
		}
		t.Run(name, func(t *testing.T) {
			t.Cleanup(config.SetEdition(config.EditionCore))
			f := newBSFixture(t)
			a := f.login(bsChromeUA)
			b := f.login(bsSafariUA)
			script := f.login("")
			bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false),
				"instrument: the script is authenticated before the race")
			release := make(chan struct{})
			var releaseOnce sync.Once
			unblock := func() { releaseOnce.Do(func() { close(release) }) }
			held, restoreHold := middleware.SetBrowserSessionWriteHoldForTest(release)
			var workers sync.WaitGroup
			restoreLock := func() {}
			t.Cleanup(func() {
				unblock()
				restoreLock()
				workers.Wait() // neither request is abandoned on a fatal assertion
				restoreHold()
			})
			loginDone := make(chan *httptest.ResponseRecorder, 1)
			changeDone := make(chan *httptest.ResponseRecorder, 1)
			startLogin := func() {
				workers.Add(1)
				go func() {
					defer workers.Done()
					loginDone <- f.tryLogin(bsUsername, bsPassword, "Q12-C")
				}()
			}
			startChange := func() {
				workers.Add(1)
				go func() {
					defer workers.Done()
					changeDone <- f.do(http.MethodPost, "/api/v1/auth/change-password", a,
						`{"current_password":"`+bsPassword+`","new_password":"BS-NewPassw0rd-2"}`, nil, true)
				}()
			}
			if signInFirst {
				startLogin()
			} else {
				startChange()
			}
			select {
			case <-held:
			case <-time.After(bsCloseWindow):
				t.Fatal("instrument: the first operation never reached its in-lock file-write barrier")
			}
			contender := make(chan struct{})
			var contenderOnce sync.Once
			restoreLock = middleware.SetBrowserSessionRegistryLockHookForTest(func() {
				contenderOnce.Do(func() { close(contender) })
			})
			if signInFirst {
				startChange()
			} else {
				startLogin()
			}
			select {
			case <-contender:
			case <-time.After(bsCloseWindow):
				t.Fatal("instrument: the competing operation never reached the held registry lock")
			}
			select {
			case rec := <-loginDone:
				t.Fatalf("login answered %d before the first in-lock write was released", rec.Code)
			case rec := <-changeDone:
				t.Fatalf("password change answered %d before the first in-lock write was released", rec.Code)
			default:
			}
			unblock()
			var login, change *httptest.ResponseRecorder
			select {
			case login = <-loginDone:
			case <-time.After(bsCloseWindow):
				t.Fatal("login did not finish after releasing the barrier")
			}
			select {
			case change = <-changeDone:
			case <-time.After(bsCloseWindow):
				t.Fatal("password change did not finish after releasing the barrier")
			}
			workers.Wait()
			restoreLock()
			require.Equal(t, http.StatusOK, change.Code, "the password change succeeds: %s", change.Body.String())
			if signInFirst {
				require.Equal(t, http.StatusOK, login.Code, "C signed in before the change: %s", login.Body.String())
				c := bsJarFromResponse(t, login)
				bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, c, "", nil, false), "the later change ended C")
			} else {
				require.Equal(t, http.StatusUnauthorized, login.Code,
					"C waited and checked the NEW stored password, so the old one is refused: %s", login.Body.String())
			}
			for _, jar := range []*bsJar{a, b, script} {
				bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, jar, "", nil, false), "no old-password browser survived")
			}
			bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, nil, "", bearerHeader(script.Bearer), false), "the app token ended too")
			require.Empty(t, bsDiskIDs(t, f.home), "neither ordering leaves a browser sign-in made with the old password")
		})
	}
}

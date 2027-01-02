// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package security

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSetAllowInternal_SharedWithClones: the list is one for a checker and
// its clones, the gateway-origin exception stays with the clone.
func TestSetAllowInternal_SharedWithClones(t *testing.T) {
	const preview = "http://localhost:5000/preview/a/"
	ip := net.ParseIP("10.1.2.3")
	checker := NewSSRFChecker([]string{"10.1.2.3"})
	clone := checker.CloneWithGatewayOrigin("localhost", 5000)
	require.NoError(t, clone.CheckIP(ip))

	checker.SetAllowInternal([]string{"192.168.0.0/16"})
	assert.True(t, IsBlockedAddress(checker.CheckIP(ip)))
	assert.True(t, IsBlockedAddress(clone.CheckIP(ip)))
	assert.NoError(t, clone.CheckIP(net.ParseIP("192.168.7.7")))
	assert.NoError(t, clone.CheckURL(t.Context(), preview))
	assert.Error(t, checker.CheckURL(t.Context(), preview))
}

// TestSetAllowInternal_ZeroValue: a checker built without its constructor
// takes a list and still blocks everything that is not on it.
func TestSetAllowInternal_ZeroValue(t *testing.T) {
	var checker SSRFChecker
	checker.SetAllowInternal([]string{"10.1.2.3"})
	assert.NoError(t, checker.CheckIP(net.ParseIP("10.1.2.3")))
	assert.True(t, IsBlockedAddress(checker.CheckIP(net.ParseIP("10.1.2.4"))))
}

// TestSafeClient_KeptConnectionFollowsTheList: a connection opened while the
// address was listed is not used again after the address was removed, and an
// unchanged list does not cost a new connection.
func TestSafeClient_KeptConnectionFollowsTheList(t *testing.T) {
	var opened, hits atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		_, err := io.WriteString(w, "ok")
		assert.NoError(t, err)
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	checker := NewSSRFChecker([]string{"127.0.0.1"})
	client := checker.SafeClient()
	get := func() error {
		resp, err := client.Get(srv.URL)
		if err != nil {
			return err
		}
		_, err = io.Copy(io.Discard, resp.Body)
		return errors.Join(err, resp.Body.Close())
	}
	require.NoError(t, get())
	checker.SetAllowInternal([]string{"127.0.0.1"})
	require.NoError(t, get())
	require.Equal(t, int32(1), opened.Load(), "the same list again keeps the open connection")

	checker.SetAllowInternal(nil)
	err := get()
	assert.True(t, IsBlockedAddress(err), "got %v", err)
	assert.Equal(t, int32(2), hits.Load(), "nothing may arrive after the removal")

	checker.SetAllowInternal([]string{"127.0.0.0/8"})
	assert.NoError(t, get())
}

// TestSetStrictness_UnknownMeansMedium: an empty or unknown level never
// switches the guard to something weaker than the default.
func TestSetStrictness_UnknownMeansMedium(t *testing.T) {
	guard := NewPromptGuard(StrictnessHigh)
	for _, level := range []Strictness{"", "HIGH", "off"} {
		guard.SetStrictness(level)
		assert.Equal(t, StrictnessMedium, guard.Strictness(), "level %q", level)
	}
	guard.SetStrictness(StrictnessLow)
	assert.Equal(t, StrictnessLow, guard.Strictness())
}

// twoListResolver answers with addresses of which some are only on the first
// list and one only on the second; changeList runs while they are checked.
type twoListResolver struct{ changeList func() }

func (r twoListResolver) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	addrs := make([]net.IPAddr, 0, 20002)
	addrs = append(addrs, net.IPAddr{IP: net.ParseIP("10.1.0.1")})
	for range 20000 {
		addrs = append(addrs, net.IPAddr{IP: net.ParseIP("10.2.0.1")})
	}
	addrs = append(addrs, net.IPAddr{IP: net.ParseIP("10.3.0.1")})
	go r.changeList()
	return addrs, nil
}

type liveSettingsLookupFunc func(context.Context, string) ([]net.IPAddr, error)

func (lookup liveSettingsLookupFunc) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return lookup(ctx, host)
}

// TestCheckHost_OneListPerDecision: the host has an address that is not on the
// first list and another that is not on the second. Neither list allows it, so
// a change in the middle of the check must not let it through either.
func TestCheckHost_OneListPerDecision(t *testing.T) {
	first := []string{"10.1.0.1", "10.2.0.1"}
	second := []string{"10.3.0.1", "10.2.0.1"}
	t.Run("list changes during lookup", func(t *testing.T) {
		checker := NewSSRFChecker(first)
		checker.SetResolver(liveSettingsLookupFunc(func(_ context.Context, _ string) ([]net.IPAddr, error) {
			checker.SetAllowInternal(second)
			return []net.IPAddr{{IP: net.ParseIP("10.1.0.1")}, {IP: net.ParseIP("10.3.0.1")}}, nil
		}))
		_, err := checker.CheckHost(t.Context(), "service.example")
		require.True(t, IsBlockedAddress(err), "got %v", err)
		require.ErrorContains(t, err, "resolved to blocked IP 10.1.0.1:")
	})
	for range 30 {
		checker := NewSSRFChecker(first)
		changed := make(chan struct{})
		checker.SetResolver(twoListResolver{changeList: func() {
			checker.SetAllowInternal(second)
			close(changed)
		}})
		_, err := checker.CheckHost(t.Context(), "service.example")
		<-changed
		require.True(t, IsBlockedAddress(err), "got %v", err)
	}
}

// TestAllowListNotes: what a changed list is warned about.
func TestAllowListNotes(t *testing.T) {
	longest, tooLong := strings.Repeat("a", 63)+".example", strings.Repeat("a", 64)+".example"
	openAll, unreadable := AllowListNotes([]string{
		"10.0.0.0/8", "0.0.0.0/0", "192.168.1.5", "::1", "::/0", "service.example", "localhost", " 10.1.1.1 ",
		"1.2.3.4/0", "10.0.0.0/99", "", "  ", "two words", "service.example:8080", "[::1]", "*.example",
		"office!.example", "service..example", ".example", "-a.example", "a-.example",
		"my_service", "a-b.c1.example", "service.example.", longest, tooLong,
	})
	assert.Equal(t, []string{"0.0.0.0/0", "::/0", "1.2.3.4/0"}, openAll)
	assert.Equal(t, []string{"10.0.0.0/99", "", "  ", "two words", "service.example:8080", "[::1]", "*.example",
		"office!.example", "service..example", ".example", "-a.example", "a-.example", tooLong}, unreadable)
}

// TestLiveSettings_ChangeWhileInUse is for the race detector.
func TestLiveSettings_ChangeWhileInUse(t *testing.T) {
	requestInFlight := make(chan struct{})
	releaseRequest := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/held" {
			close(requestInFlight)
			<-releaseRequest
		}
		_, err := io.WriteString(w, "ok")
		assert.NoError(t, err)
	}))
	t.Cleanup(srv.Close)
	release := sync.OnceFunc(func() { close(releaseRequest) })
	defer release()
	checker := NewSSRFChecker([]string{"127.0.0.1"})
	client := checker.SafeClient()
	guard := NewPromptGuard(StrictnessLow)

	var wg, reading sync.WaitGroup
	stop := make(chan struct{})
	t.Cleanup(func() {
		close(stop)
		wg.Wait()
	})

	heldResult := make(chan error, 1)
	wg.Go(func() {
		resp, err := client.Get(srv.URL + "/held")
		if err == nil {
			_, err = io.Copy(io.Discard, resp.Body)
			err = errors.Join(err, resp.Body.Close())
		}
		heldResult <- err
	})
	select {
	case <-requestInFlight:
	case err := <-heldResult:
		t.Fatalf("held request ended before reaching the server: %v", err)
	}

	start := make(chan struct{})
	for range 4 {
		wg.Add(1)
		reading.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for first := true; ; first = false {
				select {
				case <-stop:
					return
				default:
				}
				// Allowed or refused, depending on the moment: only races count here.
				if resp, err := client.Get(srv.URL); err == nil {
					_, err = io.Copy(io.Discard, resp.Body)
					if err = errors.Join(err, resp.Body.Close()); err != nil {
						t.Log("answer cut off by a change:", err)
					}
				}
				_ = guard.Sanitize("text", false)
				if first {
					reading.Done()
				}
			}
		}()
	}
	const changes = 100
	for i := range changes {
		switch i {
		case 1:
			close(start)
		case changes - 1:
			reading.Wait()
		}
		if i%2 == 0 {
			checker.SetAllowInternal(nil)
			guard.SetStrictness(StrictnessHigh)
		} else {
			checker.SetAllowInternal([]string{"127.0.0.1"})
			guard.SetStrictness(StrictnessLow)
		}
	}
	release()
	require.NoError(t, <-heldResult)
}

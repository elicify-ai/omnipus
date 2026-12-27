package providers

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
)

const (
	laneB1FactsProvider = "openrouter"
	laneB1FactsRef      = "OPENROUTER_API_KEY"
	// The built-in catalog's primary OpenRouter API URL.
	laneB1FactsAddress    = "https://openrouter.ai/api/v1"
	laneB1FactsOwnAddress = "https://images.example.invalid/v1"
	laneB1FakeKey         = "fixture-not-a-live-key"
)

func laneB1FactsStore(t *testing.T) *credentials.Store {
	t.Helper()
	store := credentials.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	if err := store.UnlockWithKey(bytes.Repeat([]byte{0x71}, 32)); err != nil {
		t.Fatalf("unlock temporary test store: %v", err)
	}
	t.Cleanup(store.Close)
	return store
}

func laneB1StoreValue(t *testing.T, store *credentials.Store, ref, value string) {
	t.Helper()
	if err := store.Set(ref, value); err != nil {
		t.Fatalf("seed temporary store reference: %v", err)
	}
	if got, err := store.Get(ref); err != nil || got != value {
		t.Fatalf("temporary store did not store fixture value: %v", err)
	}
}

func laneB1FactRow(provider, ref, address string) *config.ModelConfig {
	return &config.ModelConfig{Provider: provider, Model: "fixture-chat-model", APIKeyRef: ref, APIBase: address}
}

func laneB1AssertProviderFacts(t *testing.T, store *credentials.Store, provider string, want images.ProviderFacts, rows ...*config.ModelConfig) {
	t.Helper()
	if got := ImageProviderFacts(&config.Config{Providers: rows}, store, provider); got != want {
		t.Errorf("facts for %q = %+v, want %+v", provider, got, want)
	}
}

// FR-05 / B1 §4. A process env value is not a credential after the real
// store entry is removed; the connected case runs on the same row first.
func TestLaneB12310ImageProviderFactsReadsOnlyAStoredNonblankAPIKey(t *testing.T) {
	laneB1BlockHTTP(t)
	for _, tc := range []struct {
		name, ref, value  string
		insert, connected bool
	}{
		{"nonblank key", laneB1FactsRef, laneB1FakeKey, true, true},
		{"empty stored key", laneB1FactsRef, "", true, false},
		{"whitespace stored key", laneB1FactsRef, " \t ", true, false},
		{"reference without key", laneB1FactsRef, "", false, false},
		{"stored key without reference", "", laneB1FakeKey, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := laneB1FactsStore(t)
			if tc.insert {
				laneB1StoreValue(t, store, laneB1FactsRef, tc.value)
			}
			row := laneB1FactRow(laneB1FactsProvider, tc.ref, laneB1FactsAddress)
			laneB1AssertProviderFacts(t, store, laneB1FactsProvider, images.ProviderFacts{Configured: true, Connected: tc.connected}, row)
		})
	}
	t.Run("deleted key remains in process environment", func(t *testing.T) {
		store := laneB1FactsStore(t)
		laneB1StoreValue(t, store, laneB1FactsRef, laneB1FakeKey)
		t.Setenv(laneB1FactsRef, laneB1FakeKey)
		row := laneB1FactRow(laneB1FactsProvider, laneB1FactsRef, laneB1FactsAddress)
		laneB1AssertProviderFacts(t, store, laneB1FactsProvider, images.ProviderFacts{Configured: true, Connected: true}, row)
		if err := store.Delete(laneB1FactsRef); err != nil {
			t.Fatalf("remove temporary key: %v", err)
		}
		var notFound *credentials.NotFoundError
		if _, err := store.Get(laneB1FactsRef); !errors.As(err, &notFound) {
			t.Fatalf("fixture key was not removed: %v", err)
		}
		if os.Getenv(laneB1FactsRef) != laneB1FakeKey {
			t.Fatal("fixture key must still be in process environment")
		}
		laneB1AssertProviderFacts(t, store, laneB1FactsProvider, images.ProviderFacts{Configured: true}, row)
	})
}

// No sockets are opened: the test intercepts the HTTP transport used by the
// default client, OAuth refresh, and clones of that transport. A control HTTP
// request proves the counter can see an attempt and block it before dialing.
// This helper and its caller are deliberately not parallel tests.
func laneB1BlockHTTP(t *testing.T) *atomic.Int32 {
	t.Helper()
	prev := http.DefaultTransport
	var count atomic.Int32
	dialBlocked := errors.New("B1 fixture blocked dial before network")
	http.DefaultTransport = &http.Transport{
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			count.Add(1)
			return nil, dialBlocked
		},
	}
	t.Cleanup(func() {
		http.DefaultTransport = prev
		if n := count.Load(); n != 0 {
			t.Errorf("reading provider facts tried to dial %d times, want 0", n)
		}
	})
	resp, err := http.DefaultClient.Get("http://b1-control.example.invalid/")
	if resp != nil {
		resp.Body.Close()
	}
	if !errors.Is(err, dialBlocked) || count.Load() != 1 {
		t.Fatalf("no-network guard self-check: attempts=%d, error=%v", count.Load(), err)
	}
	count.Store(0)
	return &count
}

func TestLaneB12310ImageProviderFactsPeeksOwnedSignInWithoutRefreshing(t *testing.T) {
	dials := laneB1BlockHTTP(t)
	for _, tc := range []struct {
		name, provider    string
		insert, connected bool
		expiryFromNow     time.Duration
	}{
		{"signed out", "openai-chatgpt", false, false, 0},
		{"stored sign-in", "openai-chatgpt", true, true, 24 * time.Hour},
		{"expired sign-in still stored", "openai-chatgpt", true, true, -24 * time.Hour},
		{"same vendor entry owned by another provider", "openai", true, false, 24 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := laneB1FactsStore(t)
			entry := credentials.OAuthEntryName("openai") // owner is openai-chatgpt, not openai
			var before string
			if tc.insert {
				setStoredOAuthCred(t, store, entry, storeOAuthCred{
					AccessToken: "fixture-access", RefreshToken: "fixture-refresh", ExpiresAt: time.Now().Add(tc.expiryFromNow),
				})
				var err error
				before, err = store.Get(entry)
				if err != nil {
					t.Fatalf("read test sign-in before facts: %v", err)
				}
			}
			row := &config.ModelConfig{Provider: tc.provider, AuthMethod: config.AuthMethodSignIn}
			laneB1AssertProviderFacts(t, store, tc.provider, images.ProviderFacts{Configured: true, Connected: tc.connected}, row)
			if tc.insert {
				if after, err := store.Get(entry); err != nil || after != before {
					t.Errorf("reading facts rewrote the stored sign-in or made it unreadable: %v", err)
				}
			}
			if n := dials.Swap(0); n != 0 {
				t.Errorf("reading stored sign-in tried to dial %d times, want 0", n)
			}
		})
	}
}

func TestLaneB12310ImageProviderFactsChecksAllMatchingRowsAndNormalizesCatalogSlash(t *testing.T) {
	laneB1BlockHTTP(t)
	store := laneB1FactsStore(t)
	laneB1StoreValue(t, store, laneB1FactsRef, laneB1FakeKey)
	canonical := laneB1FactRow(laneB1FactsProvider, laneB1FactsRef, laneB1FactsAddress)
	trailing := laneB1FactRow(laneB1FactsProvider, laneB1FactsRef, laneB1FactsAddress+"/")
	custom := laneB1FactRow(laneB1FactsProvider, "MISSING_IMAGE_KEY", laneB1FactsOwnAddress)
	other := laneB1FactRow("anthropic", laneB1FactsRef, laneB1FactsOwnAddress)
	for _, tc := range []struct {
		name string
		want images.ProviderFacts
		rows []*config.ModelConfig
	}{
		{"canonical", images.ProviderFacts{Configured: true, Connected: true}, []*config.ModelConfig{canonical}},
		{"catalog trailing slash", images.ProviderFacts{Configured: true, Connected: true}, []*config.ModelConfig{trailing}},
		{"different provider not counted", images.ProviderFacts{}, []*config.ModelConfig{other}},
		{"different provider does not add custom address", images.ProviderFacts{Configured: true, Connected: true}, []*config.ModelConfig{canonical, other}},
		{"later row adds custom address", images.ProviderFacts{Configured: true, Connected: true, OwnAddress: true}, []*config.ModelConfig{canonical, custom}},
		{"later row adds connection", images.ProviderFacts{Configured: true, Connected: true, OwnAddress: true}, []*config.ModelConfig{custom, canonical}},
		{"custom address without key still counts", images.ProviderFacts{Configured: true, OwnAddress: true}, []*config.ModelConfig{custom}},
		{"key with no address override", images.ProviderFacts{Configured: true, Connected: true}, []*config.ModelConfig{laneB1FactRow(laneB1FactsProvider, laneB1FactsRef, "")}},
	} {
		t.Run(tc.name, func(t *testing.T) { laneB1AssertProviderFacts(t, store, laneB1FactsProvider, tc.want, tc.rows...) })
	}
	// This catalog connection publishes separate primary and Anthropic URLs.
	// Use the requested protocol rather than comparing every row to the primary.
	const secondary = "https://api.deepseek.com/anthropic"
	row := laneB1FactRow("deepseek", laneB1FactsRef, secondary)
	row.Protocol = "anthropic"
	laneB1AssertProviderFacts(t, store, "deepseek", images.ProviderFacts{Configured: true, Connected: true}, row)
	row.APIBase = "https://api.deepseek.com"
	laneB1AssertProviderFacts(t, store, "deepseek", images.ProviderFacts{Configured: true, Connected: true, OwnAddress: true}, row)
}

// ModelConfig deliberately does not serialize or export its virtual marker.
// Set that marker on one freshly allocated test fixture, and check the real
// IsVirtual accessor before passing the row across the package boundary.
func laneB1VirtualFactRow(t *testing.T, row *config.ModelConfig) *config.ModelConfig {
	t.Helper()
	field := reflect.ValueOf(row).Elem().FieldByName("isVirtual")
	if field.Kind() != reflect.Bool || !field.CanAddr() {
		t.Fatal("BLOCKED: cannot build a virtual ModelConfig fixture — required by B1 §4")
	}
	reflect.NewAt(field.Type(), field.Addr().UnsafePointer()).Elem().SetBool(true)
	if !row.IsVirtual() {
		t.Fatal("virtual fixture control: IsVirtual() returned false")
	}
	return row
}

func TestLaneB12310ImageProviderFactsIgnoresSeedAndVirtualRows(t *testing.T) {
	laneB1BlockHTTP(t)
	store := laneB1FactsStore(t)
	laneB1StoreValue(t, store, laneB1FactsRef, laneB1FakeKey)
	seed := &config.ModelConfig{Provider: laneB1FactsProvider, Model: "seed-model", Protocol: "openai-compatible"}
	virtual := laneB1VirtualFactRow(t, laneB1FactRow(laneB1FactsProvider, laneB1FactsRef, laneB1FactsOwnAddress))
	canonical := laneB1FactRow(laneB1FactsProvider, "MISSING_IMAGE_KEY", laneB1FactsAddress)
	for _, tc := range []struct {
		name string
		want images.ProviderFacts
		rows []*config.ModelConfig
	}{
		{"untouched seed", images.ProviderFacts{}, []*config.ModelConfig{seed}},
		{"virtual", images.ProviderFacts{}, []*config.ModelConfig{virtual}},
		{"one real row", images.ProviderFacts{Configured: true}, []*config.ModelConfig{nil, seed, virtual, canonical}},
	} {
		t.Run(tc.name, func(t *testing.T) { laneB1AssertProviderFacts(t, store, laneB1FactsProvider, tc.want, tc.rows...) })
	}
}

func laneB1CaptureFactsLog(t *testing.T) func() string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "facts.log")
	savedLevel := logger.GetLevel()
	logger.SetLevel(logger.DEBUG)
	t.Cleanup(func() { logger.SetLevel(savedLevel) })
	if err := logger.EnableFileLogging(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(logger.DisableFileLogging)
	var std bytes.Buffer
	oldSlog := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&std, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(oldSlog) })
	read := func() string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n" + std.String()
	}
	logger.Info("lane B1 product logger control")
	slog.Info("lane B1 standard logger control")
	control := read()
	if !strings.Contains(control, "lane B1 product logger control") || !strings.Contains(control, "lane B1 standard logger control") {
		t.Fatal("log capture self-check: expected both control messages")
	}
	return read
}

// FR-05 and B1 §4/N5. Use actual missing, locked and unreadable stores;
// preserve configured/own-address facts even when the key cannot be read.
func TestLaneB12310ImageProviderFactsExplainsStoreFailures(t *testing.T) {
	laneB1BlockHTTP(t)
	for _, state := range []string{"missing", "locked", "unreadable"} {
		t.Run(state, func(t *testing.T) {
			var store *credentials.Store
			var why []string
			switch state {
			case "missing":
				why = []string{"missing", "unavailable", "not available", "not initialized", "no key store", "no credential store", "not configured", "nil"}
			case "locked":
				store = laneB1FactsStore(t)
				laneB1StoreValue(t, store, laneB1FactsRef, laneB1FakeKey)
				store.Close()
				if _, err := store.Get(laneB1FactsRef); !errors.Is(err, credentials.ErrStoreLocked) {
					t.Fatalf("lock fixture control returned %v", err)
				}
				why = []string{"key store is locked"}
			case "unreadable":
				store = laneB1FactsStore(t)
				// A directory at the credential file path fails reads even as root.
				if err := os.Mkdir(store.Path(), 0700); err != nil {
					t.Fatal(err)
				}
				if _, err := store.Get(laneB1FactsRef); err == nil || !strings.Contains(err.Error(), "read store file") {
					t.Fatalf("unreadable fixture control returned %v", err)
				}
				why = []string{"unreadable", "read store file", "cannot read", "could not read", "failed to read", "read failed", "is a directory"}
			}
			readLog := laneB1CaptureFactsLog(t)
			row := laneB1FactRow(laneB1FactsProvider, laneB1FactsRef, laneB1FactsOwnAddress)
			laneB1AssertProviderFacts(t, store, laneB1FactsProvider, images.ProviderFacts{Configured: true, OwnAddress: true}, row)
			out := strings.ToLower(readLog())
			if !strings.Contains(out, "store") {
				t.Errorf("%s store: facts log did not identify the store", state)
			}
			for _, reason := range why {
				if strings.Contains(out, reason) {
					return
				}
			}
			t.Errorf("%s store: facts log did not identify why the store could not be read; want one of %q", state, why)
		})
	}
}

// B1 §4: an address for an uncatalogued provider is its own address;
// a stored key still makes that configured row connected.
func TestLaneB12310ImageProviderFactsTreatsUncataloguedAddressAsOwn(t *testing.T) {
	laneB1BlockHTTP(t)
	const provider, ref = "b1-fixture-uncatalogued-provider", "B1_UNCATALOGUED_FIXTURE_KEY"
	if _, ok := CatalogEndpoint(provider, ""); ok {
		t.Fatalf("fixture provider %q must be absent from the embedded catalog", provider)
	}
	store := laneB1FactsStore(t)
	laneB1StoreValue(t, store, ref, laneB1FakeKey)
	row := laneB1FactRow(provider, ref, laneB1FactsOwnAddress)
	laneB1AssertProviderFacts(t, store, provider, images.ProviderFacts{Configured: true, Connected: true, OwnAddress: true}, row)
}

func TestLaneB12310ImageProviderFactsReturnsZeroForNilConfig(t *testing.T) {
	laneB1BlockHTTP(t)
	store := laneB1FactsStore(t)
	defer func() {
		if failure := recover(); failure != nil {
			t.Fatalf("ImageProviderFacts(nil, …) panicked: %v; want zero facts", failure)
		}
	}()
	if got := ImageProviderFacts(nil, store, laneB1FactsProvider); got != (images.ProviderFacts{}) {
		t.Errorf("ImageProviderFacts(nil, …) = %+v, want zero facts", got)
	}
}

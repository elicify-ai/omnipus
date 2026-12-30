package session

// unified_auto_approve_off_test.go — RED (#1604 Q2, test author):
// a chat's per-chat Auto-approve switch set to OFF is kept in the chat's own
// meta.json and survives a restart (CA ruling 241, founder decision 10 Dec
// 2026). Only OFF is stored; ON, or clearing, removes it.
//
// SPEC: docs/internal/specs/1604-q2-chat-auto-approve-off-survives-restart.md
// (rows S1..S7). Expected values come from the ruling text, never from the
// implementation.
//
// INTERFACE THE DEVELOPER MUST PROVIDE (names pinned by the spec):
//   - SessionMeta.AutoApproveOff bool `json:"auto_approve_off,omitempty"`
//   - MetaPatch.AutoApproveOff *bool (nil = leave; &true = OFF; &false = remove)
//
// These tests reach the new MetaPatch field by reflection, so this file
// compiles today and fails at "MetaPatch has no field AutoApproveOff" — the
// right reason — and not on a build error that would hide every other test.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
)

const autoApproveOffKey = "auto_approve_off"

// patchAutoApproveOff applies MetaPatch{AutoApproveOff: &v} through the real
// store, via reflection (see the file header).
func patchAutoApproveOff(t *testing.T, us *UnifiedStore, sessionID string, v bool) {
	t.Helper()
	var patch MetaPatch
	f := reflect.ValueOf(&patch).Elem().FieldByName("AutoApproveOff")
	if !f.IsValid() {
		t.Fatalf("interface missing: MetaPatch has no field AutoApproveOff (*bool) — spec 1604-Q2 section 'Interface'")
	}
	if f.Type() != reflect.TypeOf((*bool)(nil)) {
		t.Fatalf("MetaPatch.AutoApproveOff must be *bool, got %s", f.Type())
	}
	f.Set(reflect.ValueOf(&v))
	if err := us.SetMeta(sessionID, patch); err != nil {
		t.Fatalf("SetMeta(AutoApproveOff=%v): %v", v, err)
	}
}

func readMetaJSONKeys(t *testing.T, baseDir, sessionID string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(baseDir, sessionID, "meta.json"))
	if err != nil {
		t.Fatalf("read meta.json of %s: %v", sessionID, err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("parse meta.json of %s: %v", sessionID, err)
	}
	return m
}

// loadedAutoApproveOff reports whether a COLD-opened store's GetMeta carries
// the value, read through the meta's JSON name so it does not depend on which
// struct declares the Go field.
func loadedAutoApproveOff(t *testing.T, baseDir, sessionID string) (value any, present bool) {
	t.Helper()
	cold, err := NewUnifiedStore(baseDir)
	if err != nil {
		t.Fatalf("cold open: %v", err)
	}
	closeStoreAtCleanup(t, cold)
	meta, err := cold.GetMeta(sessionID)
	if err != nil || meta == nil {
		t.Fatalf("cold open: GetMeta(%s): %v", sessionID, err)
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal loaded meta: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("re-parse loaded meta: %v", err)
	}
	value, present = m[autoApproveOffKey]
	return value, present
}

func newChatForAutoApproveTest(t *testing.T, us *UnifiedStore) string {
	t.Helper()
	meta, err := us.NewSession(SessionTypeChat, "webchat", "mia")
	if err != nil {
		t.Fatalf("SETUP: NewSession: %v", err)
	}
	return meta.ID
}

// S1: OFF is written to meta.json and a cold-opened store loads it back.
func TestAutoApproveOff_S1_OffIsWrittenAndReloadedAfterColdOpen(t *testing.T) {
	baseDir := t.TempDir()
	us, err := NewUnifiedStore(baseDir)
	if err != nil {
		t.Fatalf("SETUP: %v", err)
	}
	closeStoreAtCleanup(t, us)
	id := newChatForAutoApproveTest(t, us)

	patchAutoApproveOff(t, us, id, true)

	if got := readMetaJSONKeys(t, baseDir, id)[autoApproveOffKey]; got != true {
		t.Fatalf("meta.json %q = %v, want true (OFF must be written to the chat's own meta.json)", autoApproveOffKey, got)
	}
	if v, ok := loadedAutoApproveOff(t, baseDir, id); !ok || v != true {
		t.Fatalf("after a cold open the loaded meta carries %q = %v (present=%v), want true", autoApproveOffKey, v, ok)
	}
}

// S2: setting it back to ON (patch false) or clearing removes the key — from
// the file and from a cold load. Never "auto_approve_off": false.
func TestAutoApproveOff_S2_OnOrClearRemovesTheKey(t *testing.T) {
	baseDir := t.TempDir()
	us, err := NewUnifiedStore(baseDir)
	if err != nil {
		t.Fatalf("SETUP: %v", err)
	}
	closeStoreAtCleanup(t, us)
	id := newChatForAutoApproveTest(t, us)

	patchAutoApproveOff(t, us, id, true)
	if _, ok := readMetaJSONKeys(t, baseDir, id)[autoApproveOffKey]; !ok {
		t.Fatalf("SETUP: OFF was not written, so removal cannot be tested")
	}
	patchAutoApproveOff(t, us, id, false)

	if v, ok := readMetaJSONKeys(t, baseDir, id)[autoApproveOffKey]; ok {
		t.Fatalf("meta.json still has %q = %v after ON/clear; the key must be removed (omitempty)", autoApproveOffKey, v)
	}
	if v, ok := loadedAutoApproveOff(t, baseDir, id); ok {
		t.Fatalf("cold load still carries %q = %v after ON/clear", autoApproveOffKey, v)
	}
}

// S3: an unrelated identity rewrite (title rename) keeps OFF — the codec pair
// u5IdentityFromMeta / u5ComposeUnifiedMeta must carry the field.
func TestAutoApproveOff_S3_UnrelatedIdentityUpdateKeepsOff(t *testing.T) {
	baseDir := t.TempDir()
	us, err := NewUnifiedStore(baseDir)
	if err != nil {
		t.Fatalf("SETUP: %v", err)
	}
	closeStoreAtCleanup(t, us)
	id := newChatForAutoApproveTest(t, us)
	patchAutoApproveOff(t, us, id, true)

	title := "renamed after OFF was set"
	if err := us.SetMeta(id, MetaPatch{Title: &title}); err != nil {
		t.Fatalf("unrelated SetMeta: %v", err)
	}
	if got := readMetaJSONKeys(t, baseDir, id)[autoApproveOffKey]; got != true {
		t.Fatalf("after a title rename meta.json %q = %v, want true (the identity rewrite dropped it)", autoApproveOffKey, got)
	}
	if v, ok := loadedAutoApproveOff(t, baseDir, id); !ok || v != true {
		t.Fatalf("after a title rename the cold load carries %q = %v (present=%v), want true", autoApproveOffKey, v, ok)
	}
}

// S4: deleting the chat removes the value with its folder; no separate file
// anywhere under the store mentions it.
func TestAutoApproveOff_S4_DeleteChatLeavesNothing(t *testing.T) {
	baseDir := t.TempDir()
	us, err := NewUnifiedStore(baseDir)
	if err != nil {
		t.Fatalf("SETUP: %v", err)
	}
	closeStoreAtCleanup(t, us)
	id := newChatForAutoApproveTest(t, us)
	patchAutoApproveOff(t, us, id, true)

	if err := us.DeleteSession(id); err != nil {
		t.Fatalf("DeleteSession: %v", err)
	}
	if _, err := os.Stat(filepath.Join(baseDir, id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("chat folder still exists after delete (err=%v)", err)
	}
	// A walk or read error must fail the test, not hide a leftover. A file
	// that vanished between the listing and the read (os.ErrNotExist) is the
	// one explicit exception: it is gone, so it cannot be a leftover.
	if werr := filepath.Walk(baseDir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if strings.Contains(strings.ToLower(info.Name()), "auto_approve") {
			t.Errorf("leftover file %s: the value lives only in meta.json", p)
		}
		b, rerr := os.ReadFile(p)
		if rerr != nil {
			if errors.Is(rerr, os.ErrNotExist) {
				return nil
			}
			return rerr
		}
		if strings.Contains(string(b), autoApproveOffKey) {
			t.Errorf("leftover reference to %q in %s after the chat was deleted", autoApproveOffKey, p)
		}
		return nil
	}); werr != nil {
		t.Fatalf("scanning %s for leftovers: %v", baseDir, werr)
	}
}

// S5: a chat that never set OFF has no key (also after a title rename); an
// OLD meta.json without the key loads fine.
func TestAutoApproveOff_S5_NeverSetMeansNoKeyAndOldFilesLoad(t *testing.T) {
	baseDir := t.TempDir()
	us, err := NewUnifiedStore(baseDir)
	if err != nil {
		t.Fatalf("SETUP: %v", err)
	}
	closeStoreAtCleanup(t, us)
	id := newChatForAutoApproveTest(t, us)
	title := "plain rename"
	if err := us.SetMeta(id, MetaPatch{Title: &title}); err != nil {
		t.Fatalf("SetMeta: %v", err)
	}
	if v, ok := readMetaJSONKeys(t, baseDir, id)[autoApproveOffKey]; ok {
		t.Fatalf("a chat that never set OFF has meta.json key %q = %v", autoApproveOffKey, v)
	}

	// Compat: a hand-written pre-feature meta.json.
	const oldID = "session_autoapprove_old_meta"
	dir := filepath.Join(baseDir, oldID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := `{"id":"` + oldID + `","agent_id":"mia","status":"active","channel":"webchat",` +
		`"created_at":"2026-11-18T00:00:00Z","updated_at":"2026-11-18T00:00:00Z","partitions":[],"type":"chat"}`
	if err := os.WriteFile(filepath.Join(dir, "meta.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadedAutoApproveOff(t, baseDir, oldID); ok {
		t.Fatalf("an old meta.json without the key must load as 'not set'")
	}
}

// S6: OFF on one chat does not touch a second chat's file or load.
func TestAutoApproveOff_S6_SecondChatUnaffected(t *testing.T) {
	baseDir := t.TempDir()
	us, err := NewUnifiedStore(baseDir)
	if err != nil {
		t.Fatalf("SETUP: %v", err)
	}
	closeStoreAtCleanup(t, us)
	a := newChatForAutoApproveTest(t, us)
	b := newChatForAutoApproveTest(t, us)
	patchAutoApproveOff(t, us, a, true)

	if got := readMetaJSONKeys(t, baseDir, a)[autoApproveOffKey]; got != true {
		t.Fatalf("SETUP: chat A did not get OFF (%v)", got)
	}
	if v, ok := readMetaJSONKeys(t, baseDir, b)[autoApproveOffKey]; ok {
		t.Fatalf("chat B's meta.json has %q = %v though only chat A was set OFF", autoApproveOffKey, v)
	}
	if v, ok := loadedAutoApproveOff(t, baseDir, b); ok {
		t.Fatalf("chat B loads %q = %v", autoApproveOffKey, v)
	}
}

// S7: the value is server-only. It is in no contract file and no generated
// response type. (Guard test: passes today and must keep passing.)
func TestAutoApproveOff_S7_NotInContractOrGeneratedSession(t *testing.T) {
	typ := reflect.TypeOf(generated.Session{})
	for i := 0; i < typ.NumField(); i++ {
		f := typ.Field(i)
		tag := f.Tag.Get("json")
		if strings.Contains(strings.ToLower(f.Name), "autoapproveoff") || strings.Contains(tag, autoApproveOffKey) {
			t.Fatalf("generated.Session exposes the server-only value via field %s (%s)", f.Name, tag)
		}
	}
	root := filepath.Join("..", "..")
	for _, dir := range []string{"contracts", filepath.Join("pkg", "api", "generated"), filepath.Join("src", "lib", "api", "generated")} {
		// A walk or read error fails the test (a scan that could not read
		// cannot vouch for absence); a file that vanished mid-scan is skipped.
		if werr := filepath.Walk(filepath.Join(root, dir), func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			b, rerr := os.ReadFile(p)
			if rerr != nil {
				if errors.Is(rerr, os.ErrNotExist) {
					return nil
				}
				return rerr
			}
			if strings.Contains(string(b), autoApproveOffKey) {
				t.Errorf("%s mentions %q: it must not be in the contract or any response type", p, autoApproveOffKey)
			}
			return nil
		}); werr != nil {
			t.Fatalf("scanning %s: %v", dir, werr)
		}
	}
}

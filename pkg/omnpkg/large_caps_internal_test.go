package omnpkg

import "testing"

// TestLJCapForPackagePath: the default cap of a capture follows the kind
// whose package prefix the path extends; the bare prefix is not a file of
// that kind and the longest prefix wins (DLJ-8, DLJ-19).
func TestLJCapForPackagePath(t *testing.T) {
	if c := capForPackagePath("omnipus/agents/a1/SOUL.md"); c.Limit != LimitAgentFile || c.MaxBytes != MaxAgentFileBytes {
		t.Fatalf("agent file cap = %+v, want 1 MiB agent_file", c)
	}
	if c := capForPackagePath(AgentsPrefix); c.Limit != LimitDecoded {
		t.Fatalf("bare prefix cap = %+v, want the decoded cap", c)
	}
	if c := capForPackagePath("omnipus/other/x"); c.Limit != LimitDecoded || c.MaxBytes != CapDecodedBytes {
		t.Fatalf("unowned path cap = %+v, want the decoded cap", c)
	}
	restore := SetKindCapForTest("lj_inner", "omnipus/agents/a1/big/", 7)
	defer restore()
	if c := capForPackagePath("omnipus/agents/a1/big/x"); c.MaxBytes != 7 || c.Type != "lj_inner" {
		t.Fatalf("longest prefix did not win: %+v", c)
	}
	if c := capForPackagePath("omnipus/agents/a1/SOUL.md"); c.Limit != LimitAgentFile {
		t.Fatalf("agent row changed by an unrelated test row: %+v", c)
	}
}

// ljCapKind is a registered test kind with its own per-file cap; only Info
// is used (the embedded nil ItemKind makes any other call panic).
type ljCapKind struct{ ItemKind }

func (ljCapKind) Info() KindInfo {
	return KindInfo{Type: "lj_capkind", Prefix: "omnipus/lj_capkind/", MaxFileBytes: 7}
}

// TestLJCapForElementKindInfo: DLJ-8. A registered kind's
// KindInfo.MaxFileBytes is the cap of every file its elements list (limit
// "file" with the type), and the default cap of a capture under its prefix.
func TestLJCapForElementKindInfo(t *testing.T) {
	RegisterKind(ljCapKind{})
	t.Cleanup(func() {
		kindRegistry.mu.Lock()
		delete(kindRegistry.byType, "lj_capkind")
		kindRegistry.mu.Unlock()
	})
	want := EntryCap{MaxBytes: 7, Limit: "file", Type: "lj_capkind"}
	if got := CapForElement("lj_capkind"); got != want {
		t.Fatalf("CapForElement = %+v, want %+v", got, want)
	}
	if got := capForPackagePath("omnipus/lj_capkind/a/b.md"); got != want {
		t.Fatalf("capForPackagePath = %+v, want %+v", got, want)
	}
}

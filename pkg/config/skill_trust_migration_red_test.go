// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// Skills & Tools redesign (#1963, epic #1519 page F), order 4, re-aimed for
// the upgrade round (founder rule 2026-11-28: the upgrade leaves no upgrade
// state; C-19 "each file converts itself, nothing marks the upgrade").
//
// The C-3 one-time rewrite of the old trust words is no longer a separate
// function with a "rewrote" flag (MigrateLegacySkillTrust is deleted). An old
// word is an old-shape value of config.json and is replaced by the C-19 step B
// conversion in the same write as every other old value:
// block_unverified -> deny, warn_unverified -> ask, allow_all -> allow. An
// empty or absent value is not an old-shape value: nothing is rewritten, no
// audit entry is written, and it reads as ask.
//
// Oracles: skills-tools-redesign-spec.md C-3 ("Config" paragraph), C-19 step
// B ("a new-shape file is returned byte-identical"), S-33 (Scenario Outline,
// revision 13b) and Dataset D3 rows 1-4 and 10. The "one audit entry" half of
// S-33 is the gateway start's (test 73, TestUpgrade_TrustAuditEntry, in
// pkg/gateway); this file pins what the conversion and the load decide, which
// is what that entry is gated on (TrustFrom / TrustTo and
// (*Config).TrustConversion).

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// oldTrustWordsInThisSpec are the three words C-3 retires, spelled out here so
// the tests never read them from the code under test.
var oldTrustWordsInThisSpec = []string{"block_unverified", "warn_unverified", "allow_all"}

// storedTrustOf reads sandbox.skill_trust out of config.json bytes; "" when
// the key is absent or empty.
func storedTrustOf(t *testing.T, doc []byte) string {
	t.Helper()
	var d struct {
		Sandbox struct {
			SkillTrust *string `json:"skill_trust"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(doc, &d); err != nil {
		t.Fatalf("the config.json bytes are not valid JSON: %v\n%s", err, doc)
	}
	if d.Sandbox.SkillTrust == nil {
		return ""
	}
	return *d.Sandbox.SkillTrust
}

// assertNoOldTrustWord fails when an old trust word is still anywhere in the
// document (founder rule 2026-11-28, S-33: config.json holds no old trust word
// afterwards).
func assertNoOldTrustWord(t *testing.T, what string, doc []byte) {
	t.Helper()
	for _, w := range oldTrustWordsInThisSpec {
		if strings.Contains(string(doc), w) {
			t.Errorf("%s still holds the old trust word %q (C-3, S-33):\n%s", what, w, doc)
		}
	}
}

// TestSkillTrustMigration_LegacyValues drives Dataset D3 rows 1-4 and 10
// through the pure step B conversion on literal pre-release files.
// Traces to: BDD S-33; spec C-3, C-19 step B; Dataset D3 rows 1-4 and 10.
func TestSkillTrustMigration_LegacyValues(t *testing.T) {
	cases := []struct {
		name        string
		file        string // the stored config.json
		wantChanged bool   // whether the conversion rewrites the document
		wantStored  string // sandbox.skill_trust in the converted bytes ("" = none)
		wantFrom    string // ConfigConversion.TrustFrom ("" = no trust conversion)
		wantTo      string // ConfigConversion.TrustTo
		wantTrust   SkillTrustLevel
	}{
		{
			name:        "D3#1 block_unverified -> deny",
			file:        `{"version":1,"sandbox":{"skill_trust":"block_unverified"}}`,
			wantChanged: true, wantStored: "deny", wantFrom: "block_unverified", wantTo: "deny", wantTrust: SkillTrustDeny,
		},
		{
			name:        "D3#2 warn_unverified -> ask",
			file:        `{"version":1,"sandbox":{"skill_trust":"warn_unverified"}}`,
			wantChanged: true, wantStored: "ask", wantFrom: "warn_unverified", wantTo: "ask", wantTrust: SkillTrustAsk,
		},
		{
			name:        "D3#3 allow_all -> allow",
			file:        `{"version":1,"sandbox":{"skill_trust":"allow_all"}}`,
			wantChanged: true, wantStored: "allow", wantFrom: "allow_all", wantTo: "allow", wantTrust: SkillTrustAllow,
		},
		{
			// D3#4 / S-33 last And: an empty value is not an old-shape value.
			name:        "D3#4 stored empty is not rewritten and reads as ask",
			file:        `{"version":1,"sandbox":{"skill_trust":""}}`,
			wantChanged: false, wantStored: "", wantFrom: "", wantTo: "", wantTrust: SkillTrustAsk,
		},
		{
			// C-3: "An empty or absent value ... is read as ask" (a fresh install stores none).
			name:        "D3#4 absent value is not rewritten and reads as ask",
			file:        `{"version":1}`,
			wantChanged: false, wantStored: "", wantFrom: "", wantTo: "", wantTrust: SkillTrustAsk,
		},
		{
			// D3#10: a value already in the new vocabulary is never rewritten.
			name:        "D3#10 stored ask is not rewritten",
			file:        `{"version":1,"sandbox":{"skill_trust":"ask"}}`,
			wantChanged: false, wantStored: "ask", wantFrom: "", wantTo: "", wantTrust: SkillTrustAsk,
		},
		{
			name:        "C-3 stored allow is not rewritten",
			file:        `{"version":1,"sandbox":{"skill_trust":"allow"}}`,
			wantChanged: false, wantStored: "allow", wantFrom: "", wantTo: "", wantTrust: SkillTrustAllow,
		},
		{
			name:        "C-3 stored deny is not rewritten",
			file:        `{"version":1,"sandbox":{"skill_trust":"deny"}}`,
			wantChanged: false, wantStored: "deny", wantFrom: "", wantTo: "", wantTrust: SkillTrustDeny,
		},
		{
			// C-3: the old word is replaced "in the same write as every other
			// old global value".
			name:        "C-3 an old word converts in the same write as another old value",
			file:        `{"version":1,"sandbox":{"skill_trust":"warn_unverified"},"tools":{"manifest":{"compressed":true}}}`,
			wantChanged: true, wantStored: "ask", wantFrom: "warn_unverified", wantTo: "ask", wantTrust: SkillTrustAsk,
		},
		{
			// The file is converted for another old value, but its trust is
			// already a new word: that word is kept and no trust conversion is
			// named (the audit entry is only for a converted old word, C-3).
			name:        "C-3 a new word beside another old value is kept and names no trust conversion",
			file:        `{"version":1,"sandbox":{"skill_trust":"deny"},"tools":{"manifest":{"compressed":true}}}`,
			wantChanged: true, wantStored: "deny", wantFrom: "", wantTo: "", wantTrust: SkillTrustDeny,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := []byte(tc.file)
			inv := SkillInventory{Complete: true}
			out, conv, err := ConvertConfigJSON(in, inv)
			if err != nil {
				t.Fatalf("ConvertConfigJSON(%s) = error %v", tc.file, err)
			}
			if conv.Changed != tc.wantChanged {
				t.Errorf("Changed = %v, want %v (only an old-shape value makes the conversion rewrite the file, C-19)", conv.Changed, tc.wantChanged)
			}
			if !tc.wantChanged && !bytes.Equal(out, in) {
				t.Errorf("a file without an old-shape value must come back byte-identical (C-19 step B):\n got %s\nwant %s", out, in)
			}
			if got := storedTrustOf(t, out); got != tc.wantStored {
				t.Errorf("converted sandbox.skill_trust = %q, want %q (spec C-3, Dataset D3)", got, tc.wantStored)
			}
			if conv.TrustFrom != tc.wantFrom || conv.TrustTo != tc.wantTo {
				t.Errorf("trust conversion = %q -> %q, want %q -> %q (the audit entry of the gateway start is gated on it, C-3)",
					conv.TrustFrom, conv.TrustTo, tc.wantFrom, tc.wantTo)
			}
			if got := SkillTrustOf(storedTrustOf(t, out)); got != tc.wantTrust {
				t.Errorf("trust enforced after the conversion = %q, want %q (spec C-3, Dataset D3)", got, tc.wantTrust)
			}
			assertNoOldTrustWord(t, "the converted config.json", out)

			// Idempotent (D3#10, S-33 "a second start writes none"): the
			// converted document is new-shape, so a second pass changes nothing.
			again, conv2, err := ConvertConfigJSON(out, inv)
			if err != nil {
				t.Fatalf("second ConvertConfigJSON = error %v", err)
			}
			if conv2.Changed || conv2.TrustFrom != "" || conv2.TrustTo != "" {
				t.Errorf("a second pass changed %+v; the first pass must leave no old-shape value (S-33, D3#10)", conv2)
			}
			if !bytes.Equal(again, out) {
				t.Errorf("a second pass rewrote the document:\n got %s\nwant %s", again, out)
			}
		})
	}
}

// TestSkillTrustMigration_LoadPathRewritesOnce is the load-path observer for
// the trust half of S-33: loading a config.json that carries an old trust word
// replaces the word in the stored file, names the conversion in memory on that
// load only ((*Config).TrustConversion, C-3), and leaves the enforced trust as
// the exact translation; an empty value is not rewritten; a second load
// converts nothing and names nothing. The audit entry itself is observed by
// test 73 (TestUpgrade_TrustAuditEntry), which owns the gateway start.
// Traces to: BDD S-33; spec C-3, C-19; Dataset D3 rows 1-4 and 10.
func TestSkillTrustMigration_LoadPathRewritesOnce(t *testing.T) {
	cases := []struct {
		name        string
		file        string
		wantStored  string // sandbox.skill_trust in the stored file after every load
		wantFrom    string // the first load's conversion ("" = none)
		wantTo      string
		wantEnforce SkillTrustLevel
	}{
		{"D3#1 block_unverified -> deny", `{"version":1,"sandbox":{"skill_trust":"block_unverified"}}`, "deny", "block_unverified", "deny", SkillTrustDeny},
		{"D3#2 warn_unverified -> ask", `{"version":1,"sandbox":{"skill_trust":"warn_unverified"}}`, "ask", "warn_unverified", "ask", SkillTrustAsk},
		{"D3#3 allow_all -> allow", `{"version":1,"sandbox":{"skill_trust":"allow_all"}}`, "allow", "allow_all", "allow", SkillTrustAllow},
		{"D3#4 stored empty is not rewritten", `{"version":1,"sandbox":{"skill_trust":""}}`, "", "", "", SkillTrustAsk},
		{"D3#4 absent value is not rewritten", `{"version":1}`, "", "", "", SkillTrustAsk},
		{"D3#10 stored ask, start twice", `{"version":1,"sandbox":{"skill_trust":"ask"}}`, "ask", "", "", SkillTrustAsk},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(path, []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}

			cfg, err := LoadConfig(path)
			if err != nil {
				t.Fatalf("LoadConfig = error %v", err)
			}
			first, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := storedTrustOf(t, first); got != tc.wantStored {
				t.Errorf("after the first load the stored sandbox.skill_trust = %q, want %q (S-33)", got, tc.wantStored)
			}
			assertNoOldTrustWord(t, "config.json after the first load", first)
			from, to, ok := cfg.TrustConversion()
			if from != tc.wantFrom || to != tc.wantTo || ok != (tc.wantFrom != "") {
				t.Errorf("first load TrustConversion() = (%q, %q, %v), want (%q, %q, %v) (C-3: kept in memory for the gateway start's one audit entry)",
					from, to, ok, tc.wantFrom, tc.wantTo, tc.wantFrom != "")
			}
			if got := cfg.Sandbox.EffectiveSkillTrust(); got != tc.wantEnforce {
				t.Errorf("first load enforces trust %q, want %q (C-3)", got, tc.wantEnforce)
			}

			cfg2, err := LoadConfig(path)
			if err != nil {
				t.Fatalf("second LoadConfig = error %v", err)
			}
			second, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := storedTrustOf(t, second); got != tc.wantStored {
				t.Errorf("after the second load the stored sandbox.skill_trust = %q, want %q (S-33)", got, tc.wantStored)
			}
			if from2, to2, ok2 := cfg2.TrustConversion(); ok2 || from2 != "" || to2 != "" {
				t.Errorf("second load TrustConversion() = (%q, %q, %v), want none: a second start finds no old word and writes no audit entry (S-33, D3#10)", from2, to2, ok2)
			}
			if got := cfg2.Sandbox.EffectiveSkillTrust(); got != tc.wantEnforce {
				t.Errorf("second load enforces trust %q, want %q (C-3)", got, tc.wantEnforce)
			}
		})
	}
}

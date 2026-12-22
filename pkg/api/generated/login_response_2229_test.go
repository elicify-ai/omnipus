// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// login_response_2229_test.go — issue #2229 RED row at the contract layer:
// the generated wire types for the two sign-in answers must marshal without
// a "token" field. Founder decision 21 Dec 2026 (Q1 A): the web app never
// stores or uses the token; Chief Architect ruling of 22 Dec 2026: token
// leaves LoginResponse AND OnboardingCompleteResponse.
//
// RED on the pre-change code: LoginResponse.Token has json tag "token"
// without omitempty (so "token" is emitted even when empty), and
// OnboardingCompleteResponse.Token is set by the local-mode handler — both
// answers therefore carry "token" on the wire today. The assertions never
// read handler output; the expected shape comes from the issue and ruling.
package generated

import (
	"encoding/json"
	"testing"
)

// TestLoginResponseWire2229_NoTokenField — RED row 1, schema side.
func TestLoginResponseWire2229_NoTokenField(t *testing.T) {
	body, err := json.Marshal(LoginResponse{Username: "admin"})
	if err != nil {
		t.Fatalf("marshal LoginResponse: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal marshalled LoginResponse: %v", err)
	}
	if _, ok := m["username"]; !ok {
		t.Fatalf("positive control: marshalled LoginResponse carries username; body=%s", body)
	}
	if tok, ok := m["token"]; ok {
		t.Fatalf("issue #2229: LoginResponse must marshal with no token field; got token=%s in %s", tok, body)
	}
}

// TestOnboardingCompleteResponseWire2229_NoTokenField — RED row 2, schema
// side: even with the local-mode handler populating the field today, the
// marshalled answer must carry no "token" key after the change. The literal
// sets Token so the assertion is red on the pre-change code; when the fix
// removes the field from the generated type, the reconciliation of this one
// initializer (drop `Token: &tok`) is part of that fix — the assertion
// itself, "no token key on the wire", is unchanged.
func TestOnboardingCompleteResponseWire2229_NoTokenField(t *testing.T) {
	tok := "made-up-sign-in-token"
	body, err := json.Marshal(OnboardingCompleteResponse{Username: "admin", Token: &tok})
	if err != nil {
		t.Fatalf("marshal OnboardingCompleteResponse: %v", err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal marshalled OnboardingCompleteResponse: %v", err)
	}
	if _, ok := m["username"]; !ok {
		t.Fatalf("positive control: marshalled OnboardingCompleteResponse carries username; body=%s", body)
	}
	if got, ok := m["token"]; ok {
		t.Fatalf("issue #2229: OnboardingCompleteResponse must marshal with no token field; got token=%s in %s", got, body)
	}
}

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// login_response_2229_test.go — issue #2229 at the contract layer: the
// generated wire types for the two sign-in answers must marshal without a
// "token" field. Founder decision 21 Dec 2026 (Q1 A): the web app never
// stores or uses the token; Chief Architect ruling of 22 Dec 2026: token
// leaves LoginResponse AND OnboardingCompleteResponse; nothing replaces it.
//
// LoginResponse.Token has json tag "token" without omitempty on the
// pre-change code, so a zero-value marshal emits "token":"" and the login
// row is RED today, green after the field leaves the type (which also makes
// it compile — the struct literal never names Token). The
// OnboardingCompleteResponse row is a GUARD (green today — omitempty and
// unset — green after): per CA refinement 22 Dec 15:51Z the schema RED is
// carried by the real-answer key-set checks in
// pkg/gateway/rest_login_token_2229_test.go, and the contract side by make
// verify-contracts.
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

// TestOnboardingCompleteResponseWire2229_NoTokenField — GUARD row at the
// type layer (re-labeled per CA refinement 22 Dec 15:51Z: the schema RED
// lives in the real-answer key-set checks — rest_login_token_2229_test.go's
// assertAnswerKeys2229 — and the contracts are guarded by make
// verify-contracts). Without a populated Token the zero-value marshal emits
// no "token" key today (omitempty), so this row is green on the pre-change
// code and pins the wire shape afterwards: the marshalled answer must carry
// no "token" key. The Token initializer the first commit had was removed so
// this file compiles unchanged after the generated type loses the field.
func TestOnboardingCompleteResponseWire2229_NoTokenField(t *testing.T) {
	body, err := json.Marshal(OnboardingCompleteResponse{Username: "admin"})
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

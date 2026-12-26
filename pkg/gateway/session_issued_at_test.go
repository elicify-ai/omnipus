// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// TestHandleLogin_PersistsSessionIssuedAt and TestIssueSessionCookie_
// PersistsSessionIssuedAt are REMOVED (Chief Architect ruling P3-B, 20 Dec
// 2026, 01:27Z): their whole point was the sign-in points persisting the old
// single-slot session (session_token_hash + session_issued_at under
// gateway.users[] in config.json). That storage is gone: sign-ins live in
// their own file browser_sessions.json with their issued_at there
// (signed-in-browsers-spec.md line 287: "At gateway start the session store
// reads no session_token_hash and no session_issued_at from config.json
// (FR-100): a missing browser_sessions.json means 'no sign-ins yet'"; line
// 289: the fields are removed from the user configuration type together with
// every reader; no migration). The persist shape is covered by the lane C
// tests: TestBrowserSessions_SecondSignInKeepsFirst (order 1),
// TestLogout_EndsOnlyThisBrowser (order 16) and
// TestBrowserSessions_OldSingleSlotGrantsNothing (order 33). The file stays
// (no deletion) as the tombstone of the removed tests.

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// TestUserConfig_SessionIssuedAt_RoundTrip is REMOVED (Chief Architect ruling
// P3-B, 20 Dec 2026, 01:27Z): its whole point was the old single-slot session
// fields `session_token_hash` and `session_issued_at` round-tripping through
// config.json. Those fields are removed from UserConfig together with every
// reader (signed-in-browsers-spec.md line 289: "The old `session_token_hash`
// and `session_issued_at` fields are removed from the user configuration type
// together with every reader"); there is no migration and a leftover key in
// an old config.json is ignored and grants no sign-in (spec line 287, test
// order 33 TestBrowserSessions_OldSingleSlotGrantsNothing in pkg/gateway).
// Sign-ins now live in their own file browser_sessions.json (FR-100), whose
// issued_at round-trip is covered by the lane C store tests. The file stays
// (no deletion) as the tombstone of the removed test.

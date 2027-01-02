// Package browserpages serves the test pages of the browser landing spec
// (docs/internal/specs/browser-agent-parity-spec.md, section "Test pages").
//
// TEST-ONLY INFRASTRUCTURE. This package is imported exclusively by test code
// (the parity_*_test.go files in pkg/tools/browser). Nothing in the shipped
// binary may import it, and it
// must never gain production behaviour.
//
// One Server is one listener on 127.0.0.1 serving three sites distinguished
// by the Host header, because that is what makes Chrome treat an embedded
// page of the second site as its own process (spec FR-014, trial T-01):
//
//	localhost:<P>    main site   (spec: "main site is localhost")
//	127.0.0.1:<P>    second site (spec: "second site is 127.0.0.1")
//	c.localhost:<P>  third site  (spec: "third site is c.localhost")
//
// Every page records what really reached it. Page scripts report events
// (clicks, keys, files, drops, drags, scrolls — with Chrome's trusted-event
// mark) to the recorder endpoint on their own site; server-side handlers
// (form submits, logins, downloads, deletions, payments) record what the
// HTTP request actually carried. Tests read the recording through
// Server.Records and assert on it — a page's claim is only as good as the
// recording behind it.
//
// Each Start call returns an independent server on its own port, so a test
// can hold a second instance as the spec's <P2> (for example the same login
// page on a different port, S-024.4).
package browserpages

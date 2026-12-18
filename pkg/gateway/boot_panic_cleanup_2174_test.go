package gateway

import "testing"

// Oracle: #2174 round-2 brief item 3. A panic after interactive wiring must
// propagate to the caller, but only after every created preview handle has
// been closed by the boot-abort defer. This is intentionally RED, not skipped.
//
// Existing beforeStartSchedulersHookForTest and afterStartSchedulersHookForTest
// both run BEFORE the handles are constructed. No existing post-wiring hook
// exposes all three real handles to this test. The lead accepted this BLOCKED
// receipt; the same author completes the scenario once the writer adds:
//
//	SetAfterWireInteractiveServicesHookForTest(fn func(*services))
//
// backed by a nil-in-production hook, called INSIDE setupAndStartServices
// immediately after successful stg.wireInteractiveServices(), before setupPlans.
// The callback captures servedSubdirs, devServers and egressProxy, records their
// real started worker identities, and panics with a unique sentinel. The test
// recovers that sentinel, asserts all three workers/listener are stopped BEFORE
// its safety-net cleanup, then calls cleanup twice to check repeat safety.
// Never add that hook or change the abort defer in the test-author lane.
func Test2174SetupAndStartServicesPanicClosesPreviewHandles(t *testing.T) {
	t.Fatal("BLOCKED: post-wireInteractiveServices hook SetAfterWireInteractiveServicesHookForTest(fn func(*services)) not implemented — required by #2174 round-2 brief item 3; existing scheduler hooks run before the three preview handles exist")
}

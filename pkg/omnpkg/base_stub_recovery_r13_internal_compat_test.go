package omnpkg

// Lead-authorized aa79 test-only interface bridge. The B5 memory fixture
// provides no agent service; no existing method or assertion is changed.
func (*b5Host) Agents() AgentAccess { return nil }

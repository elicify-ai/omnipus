package omnpkg_test

// Historical aa79-only bridges (report13): fakeHost.Agents,
// fakeWorkspaces.JoinTeam/LeaveTeam and fakePrivate.TempDir were missing there.
// The release-merged head supplies all four in host_fake_test.go. The lead
// authorized dropping these duplicate declarations only; keep this provenance
// file under NO-DELETE. No fixture implementation or assertion is changed.

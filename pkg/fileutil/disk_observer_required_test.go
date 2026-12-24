package fileutil

// The placeholder that failed until the disk observer existed is gone. Its
// behaviour (FR-L2-5, §14.3 D73, T-58) is tested in disk_observer_test.go by
// TestDiskObserverAddsNoExtraDiskAccessPerWrite,
// TestDiskObserverNeverHoldsACallerLockWhileReporting,
// TestDiskObserverReturnsTheOriginalErrorUnchanged and
// TestDiskObserverFullQueueNeverDelaysWrite.

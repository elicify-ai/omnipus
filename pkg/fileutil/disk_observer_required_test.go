package fileutil

import "testing"

// FR-L2-5, §14.3 D73 and T-58 require these observer seams. The behavioural
// tests in disk_observer_test.go cannot execute until they are implemented;
// a compiler error is not proof that their behavioural assertions failed.
func TestDiskObserverImplementationRequired(t *testing.T) {
	t.Fatal("BLOCKED: StartDiskObserver, WriteOutcome, DiskObserverQueueSize and DiskObserverDropped not implemented — required by FR-L2-5, §14.3 D73 and T-58")
}

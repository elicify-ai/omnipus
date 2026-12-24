package config

import "sync"

// Test-only barrier for config.json writers that work from an earlier read
// (#1096 FR-099 seam, "No config.json writer can bring a removed sign-in
// back"). A writer calls configWriterBarrier with its name after it has read
// config.json and before it writes. No production path arms it.

var (
	writerBarrierMu sync.Mutex
	writerBarriers  = map[string]func() <-chan struct{}{}
)

// Config writer names for the barrier.
const (
	WriterSearXNGRepair  = "searxng-repair"
	WriterWebSearchRoles = "web-search-roles"
)

func configWriterBarrier(writer string) {
	writerBarrierMu.Lock()
	hold, ok := writerBarriers[writer]
	if ok {
		delete(writerBarriers, writer) // the next write of that writer only
	}
	writerBarrierMu.Unlock()
	if ok {
		<-hold()
	}
}

// SetConfigWriterBarrierForTest holds the next run of the named writer after
// it read config.json and before it writes, on the channel hold returns.
// stop is idempotent.
func SetConfigWriterBarrierForTest(writer string, hold func() <-chan struct{}) (stop func()) {
	writerBarrierMu.Lock()
	writerBarriers[writer] = hold
	writerBarrierMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			writerBarrierMu.Lock()
			delete(writerBarriers, writer)
			writerBarrierMu.Unlock()
		})
	}
}

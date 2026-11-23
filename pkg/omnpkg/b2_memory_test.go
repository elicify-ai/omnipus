package omnpkg_test

import (
	"bytes"
	"runtime"
	"runtime/metrics"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// B2-S-042 reader part, FR-022. Fixture memory is allocated before the
// forced-GC baseline. Heap objects (not RSS) are sampled every 1 ms.
func TestB2ReaderStreamsWithoutBundleBuffer(t *testing.T) {
	entries, doc := b2ArchiveParts(t, 50, 1)
	files := doc["files"].(map[string]any)
	for i := range entries {
		if i == 0 || entries[i].Name[len(entries[i].Name)-7:] != "SOUL.md" {
			continue
		}
		entries[i].Body = bytes.Repeat([]byte("x"), 1<<20)
		files[entries[i].Name] = map[string]any{"sha256": sha256hex(entries[i].Body), "size": len(entries[i].Body)}
	}
	raw := b2RenderArchive(t, entries, doc)
	runtime.GC()
	sample := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(sample)
	baseline := sample[0].Value.Uint64()
	stop, done := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	peak := baseline
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				samples := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
				metrics.Read(samples)
				mu.Lock()
				if n := samples[0].Value.Uint64(); n > peak {
					peak = n
				}
				mu.Unlock()
			}
		}
	}()
	report, err := omnpkg.Verify(bytes.NewReader(raw))
	close(stop)
	<-done
	runtime.KeepAlive(raw)
	runtime.KeepAlive(entries)
	require.NoError(t, err, "50 agents are valid; a cap refusal is a prerequisite failure, not memory proof")
	require.Len(t, report.FilesVerified, 150)
	mu.Lock()
	delta := peak - baseline
	mu.Unlock()
	require.Less(t, delta, uint64(32<<20), "B2-S-042: Verify buffers at most an entry copy buffer, not 50 MiB of payload")
}

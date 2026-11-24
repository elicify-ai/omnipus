package omnpkg_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"runtime"
	"runtime/metrics"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

const (
	// b2HeapBound is the spec's bound (B2-S-042, "Performance Bounds"): the peak
	// of /memory/classes/heap/objects:bytes stays below baseline + 32 MiB.
	b2HeapBound  = uint64(32 << 20)
	b2HeapMetric = "/memory/classes/heap/objects:bytes"
)

// b2MeasureHeap runs fn under the 1 ms heap sampler of "Performance Bounds".
// Everything the caller allocated BEFORE the call is part of the baseline
// (forced GC first), so only memory fn itself holds counts toward the peak.
func b2MeasureHeap(fn func()) (baseline, peak uint64) {
	runtime.GC()
	read := func() uint64 {
		samples := []metrics.Sample{{Name: b2HeapMetric}}
		metrics.Read(samples)
		return samples[0].Value.Uint64()
	}
	baseline = read()
	stop, done := make(chan struct{}), make(chan struct{})
	var mu sync.Mutex
	peak = baseline
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				n := read()
				mu.Lock()
				if n > peak {
					peak = n
				}
				mu.Unlock()
			}
		}
	}()
	fn()
	close(stop)
	<-done
	mu.Lock()
	defer mu.Unlock()
	return baseline, peak
}

// b2IncompressibleAgents builds the D1 row 9 bundle: n agents, each with an
// agent.json of 64 KiB (valid JSON whose `description` is an incompressible
// string), and SOUL.md and AGENT.md of 560 KiB of incompressible bytes. At 50
// agents that is about 57.8 MiB of files. The bytes come from a seeded PRNG,
// so a failing run is reproducible and the bundle does not shrink under zstd.
func b2IncompressibleAgents(t *testing.T, n int) []byte {
	t.Helper()
	entries, doc := b2ArchiveParts(t, n, 2)
	files := doc["files"].(map[string]any)
	elements := doc["elements"].([]map[string]any)
	prng := rand.New(rand.NewSource(20261124))
	random := func(size int) []byte {
		buf := make([]byte, size)
		_, err := prng.Read(buf)
		require.NoError(t, err)
		return buf
	}
	const recordSize, promptSize = 64 << 10, 560 << 10
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("b2-agent-%02d", i)
		rec := baseRecord(id)
		rec["name"] = fmt.Sprintf("Agent %02d", i)
		// Fix the size by trial: encode with an empty description, then fill the
		// rest of 64 KiB with base64 text (3 random bytes make 4 characters).
		rec["description"] = ""
		empty, err := json.Marshal(rec)
		require.NoError(t, err)
		rec["description"] = base64.StdEncoding.EncodeToString(random((recordSize - len(empty)) / 4 * 3))
		record, err := json.Marshal(rec)
		require.NoError(t, err)
		require.InDelta(t, recordSize, len(record), 4, "D1 row 9: agent.json of 64 KiB")
		bodies := map[string][]byte{recordPath(id): record, soulPath(id): random(promptSize), instructionsPath(id): random(promptSize)}
		var size int
		for j := range entries {
			if body, ok := bodies[entries[j].Name]; ok {
				entries[j].Body = body
				files[entries[j].Name] = map[string]any{"sha256": sha256hex(body), "size": len(body)}
				size += len(body)
			}
		}
		elements[i]["bytes"] = size
	}
	raw := b2RenderArchive(t, entries, doc)
	require.Greater(t, len(raw), 55<<20, "D1 row 9 is an upload of about 60 MiB")
	require.Less(t, len(raw), 64<<20, "and within the 64 MiB upload limit, so it is a valid upload")
	return raw
}

// B2-S-042 reader part, FR-022. Fixture memory is allocated before the
// forced-GC baseline. Heap objects (not RSS) are sampled every 1 ms. The
// repeated-byte payload makes a reader that buffers the DECODED stream visible
// (50 MiB decoded from a few KiB of bundle); the incompressible payload of D1
// row 9 makes one that buffers the bundle itself visible (about 58 MiB).
func TestB2ReaderStreamsWithoutBundleBuffer(t *testing.T) {
	t.Run("repeated_byte_payload", func(t *testing.T) {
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
		var report *omnpkg.VerifyReport
		var err error
		baseline, peak := b2MeasureHeap(func() { report, err = omnpkg.Verify(bytes.NewReader(raw)) })
		runtime.KeepAlive(raw)
		runtime.KeepAlive(entries)
		require.NoError(t, err, "50 agents are valid; a cap refusal is a prerequisite failure, not memory proof")
		require.Len(t, report.FilesVerified, 150)
		require.Less(t, peak-baseline, b2HeapBound, "B2-S-042: Verify buffers at most an entry copy buffer, not 50 MiB of payload")
	})
	t.Run("incompressible_row9_payload", func(t *testing.T) {
		raw := b2IncompressibleAgents(t, 50)
		var report *omnpkg.VerifyReport
		var err error
		baseline, peak := b2MeasureHeap(func() { report, err = omnpkg.Verify(bytes.NewReader(raw)) })
		runtime.KeepAlive(raw)
		require.NoError(t, err, "50 agents are valid; a cap refusal is a prerequisite failure, not memory proof")
		require.Len(t, report.FilesVerified, 150)
		require.Less(t, peak-baseline, b2HeapBound, "B2-S-042: Verify of a 58 MiB bundle stays within baseline + 32 MiB")
	})
}

// Instrument test for the sampler above (it needs no B2 behaviour, so it
// passes on the base): the 1 ms sampler must see a held buffer at the bound's
// size, and must not report one for a run that holds nothing. Without this, a
// sampler that never saw anything would make every memory test green. The
// spec's own positive mutation (the test-only whole-buffer switch of
// B2-S-042) needs a production seam; it is the gateway pack's BLOCKED test.
func TestB2HeapSamplerSeesAHeldBufferAtTheBound(t *testing.T) {
	var held []byte
	baseline, peak := b2MeasureHeap(func() {
		held = make([]byte, b2HeapBound+(8<<20)) // 40 MiB, the size of a whole-bundle copy
		for i := 0; i < len(held); i += 4096 {
			held[i] = 1
		}
		time.Sleep(25 * time.Millisecond) // many 1 ms ticks while it is live
	})
	runtime.KeepAlive(held)
	require.GreaterOrEqual(t, peak-baseline, b2HeapBound, "the sampler sees a 40 MiB buffer held for 25 ms")

	baseline, peak = b2MeasureHeap(func() { time.Sleep(25 * time.Millisecond) })
	require.Less(t, peak-baseline, b2HeapBound, "control: a run that holds nothing stays under the bound")
}

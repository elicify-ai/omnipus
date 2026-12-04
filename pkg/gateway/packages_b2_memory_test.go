package gateway

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/metrics"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// B2-S-042 on the gateway paths ("Performance Bounds", FR-022): a 60 MiB valid
// upload, the 50-agent review and the 50-agent export job each stay below the
// baseline plus 32 MiB of Go heap object bytes, sampled every 1 ms with a forced
// GC before the baseline.
//
// Fixtures. The review and the export job use D1 row 9 exactly: 50 agents, each
// agent.json 64 KiB with an incompressible string field and SOUL.md and AGENT.md
// 560 KiB each (about 57.8 MiB of files). D1 row 9 names random bytes, but a
// prompt must be valid text to be creatable, so the prompts are printable random
// ASCII from a seeded generator. Measured on this harness (2026-11-24): its zstd
// encoder does not shrink printable random text at all, so a bundle is as large
// as its files (50 agents with 720 KiB prompts gave 77,098,320 bytes, over the
// 64 MiB upload limit), which is why the sizes below come from the spec's row 9
// and not from an assumed compression ratio. The upload is B2-S-042's "60 MiB valid
// upload": the same agents with 576 KiB prompts, a bundle of about 59.5 MiB.

const (
	b2HeapBound  = uint64(32 << 20)
	b2HeapMetric = "/memory/classes/heap/objects:bytes"
	// D1 row 9's prompt size; the upload bundle's is b2UploadPromptSize.
	b2PromptSize       = 560 << 10
	b2UploadPromptSize = 576 << 10
	b2BenchmarkAgents  = 50
)

// b2MeasureHeap runs fn under the 1 ms heap sampler. Everything the caller
// allocated before the call is part of the baseline.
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

// The sampler must see a held buffer at the bound's size, and must not report
// one for a run that holds nothing; without this a sampler that saw nothing would
// make every memory test below green. The spec's own positive mutation (the
// test-only whole-buffer switch) needs a production seam: see
// TestPackagesB2WholeBufferSwitchTripsTheJobProbe.
func TestPackagesB2HeapSamplerSeesAHeldBufferAtTheBound(t *testing.T) {
	var held []byte
	baseline, peak := b2MeasureHeap(func() {
		held = make([]byte, b2HeapBound+(8<<20))
		for i := 0; i < len(held); i += 4096 {
			held[i] = 1
		}
		time.Sleep(25 * time.Millisecond)
	})
	runtime.KeepAlive(held)
	require.GreaterOrEqual(t, peak-baseline, b2HeapBound, "the sampler sees a 40 MiB buffer held for 25 ms")
	baseline, peak = b2MeasureHeap(func() { time.Sleep(25 * time.Millisecond) })
	require.Less(t, peak-baseline, b2HeapBound, "control: a run that holds nothing stays under the bound")
}

// b2PrintableRandom is n bytes of random printable ASCII from a seeded
// generator, so a failing run is reproducible.
func b2PrintableRandom(prng *rand.Rand, n int) []byte {
	buf := make([]byte, n)
	for i := range buf {
		buf[i] = byte(0x20 + prng.Intn(95))
	}
	return buf
}

func b2RandomDescription(prng *rand.Rand) string {
	raw := make([]byte, 48<<10) // 64 KiB once base64 encoded
	_, _ = prng.Read(raw)
	return base64.StdEncoding.EncodeToString(raw)
}

// b2BenchmarkBundle is a 60 MiB upload: n format-1 agents (so format acceptance is
// not the variable), agent.json of about 64 KiB and two prompt files of
// b2UploadPromptSize bytes of incompressible text each.
func b2BenchmarkBundle(t *testing.T, n int) []byte {
	t.Helper()
	ids, names := make([]string, n), make([]string, n)
	for i := range ids {
		ids[i], names[i] = fmt.Sprintf("bench-%02d", i), fmt.Sprintf("Bench %02d", i)
	}
	parts, doc := b2GatewayPartsFor(t, ids, names, 1)
	files := doc["files"].(map[string]any)
	prng := rand.New(rand.NewSource(20261124))
	for i := range ids {
		record, err := json.Marshal(mainRecord(ids[i], names[i], b2RandomDescription(prng)))
		require.NoError(t, err)
		parts[1+3*i].body = record
		parts[2+3*i].body = b2PrintableRandom(prng, b2UploadPromptSize)
		parts[3+3*i].body = b2PrintableRandom(prng, b2UploadPromptSize)
		for _, part := range parts[1+3*i : 4+3*i] {
			files[part.name] = map[string]any{"sha256": sha256hex(part.body), "size": len(part.body)}
		}
	}
	raw := b2GatewayRender(t, parts, doc)
	require.Greater(t, len(raw), 55<<20, "D1 row 9 / B2-S-042: an upload of about 60 MiB")
	require.Less(t, len(raw), 64<<20, "and within the 64 MiB upload limit, so it is a valid upload")
	return raw
}

func TestPackagesB2UploadStreamsWithoutBundleBuffer(t *testing.T) {
	api := packageAPI(t)
	raw := b2BenchmarkBundle(t, b2BenchmarkAgents)
	var got packageHTTP
	baseline, peak := b2MeasureHeap(func() { got = callPackageImport(t, api, raw) })
	runtime.KeepAlive(raw)
	require.Equal(t, http.StatusCreated, got.Code, "50 agents are a valid upload; a refusal is a prerequisite failure, not memory proof; body=%.300s", got.Body)
	require.Less(t, peak-baseline, b2HeapBound, "B2-S-042: upload extraction streams to disk, it never holds the 60 MiB bundle")
}

// b2SeedBenchmarkAgents puts n agents on the live roster and on disk as D1 row 9
// describes them: a 64 KiB description and two prompt files of 560 KiB of
// incompressible text each.
func b2SeedBenchmarkAgents(t *testing.T, api *restAPI, n int) []string {
	t.Helper()
	prng := rand.New(rand.NewSource(20261124))
	ids := make([]string, n)
	for i := range ids {
		id := fmt.Sprintf("bench-%02d", i)
		ids[i] = id
		seedListedAgent(t, api, config.AgentConfig{
			ID: id, Name: fmt.Sprintf("Bench %02d", i), Type: "custom", Description: b2RandomDescription(prng),
			Model: &config.AgentModelConfig{Primary: "m-1", Provider: "openrouter"},
		})
		home := filepath.Join(api.homePath, "agents", id)
		require.NoError(t, os.WriteFile(filepath.Join(home, "SOUL.md"), b2PrintableRandom(prng, b2PromptSize), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(home, "AGENT.md"), b2PrintableRandom(prng, b2PromptSize), 0o600))
	}
	return ids
}

// B2-S-042, the review and the export job of the 50 benchmark agents. The review
// answers within 10 s and the job reaches `ready` within 30 s ("Performance
// Bounds"), each under the same heap bound.
func TestPackagesB2ReviewAndExportJobStreamWithoutBundleBuffer(t *testing.T) {
	api := packageAPI(t)
	ids := b2SeedBenchmarkAgents(t, api, b2BenchmarkAgents)
	selection, err := json.Marshal(map[string]any{"scope": "agents", "agent_ids": ids})
	require.NoError(t, err)

	var plan packageHTTP
	started := time.Now()
	baseline, peak := b2MeasureHeap(func() { plan = callPackagePlanCreate(t, api, string(selection)) })
	require.Equal(t, http.StatusCreated, plan.Code, "the 50-agent review is accepted; body=%.300s", plan.Body)
	require.Less(t, time.Since(started), 10*time.Second, "Performance Bounds: the review answers within 10 s")
	require.Less(t, peak-baseline, b2HeapBound, "B2-S-042: the review measures size by writing into a byte counter")
	planID := b2String(t, planMap(t, plan.Body), "plan_id")

	var created packageHTTP
	var job map[string]any
	started = time.Now()
	baseline, peak = b2MeasureHeap(func() {
		created = b2Request(t, api, http.MethodPost, "/api/v1/packages/exports", `{"plan_id":"`+planID+`"}`)
		if created.Code != http.StatusAccepted {
			return
		}
		id := b2String(t, b2JSON(t, created.Body), "export_id")
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			job = b2JSON(t, b2Request(t, api, http.MethodGet, "/api/v1/packages/exports/"+id, "").Body)
			if state, _ := job["state"].(string); state != "building" {
				return
			}
		}
	})
	require.Equal(t, http.StatusAccepted, created.Code, "POST /packages/exports answers 202 with the job; body=%.300s", created.Body)
	require.Equal(t, "ready", job["state"], "Performance Bounds: the 50-agent job reaches ready within 30 s; job=%v", job)
	require.Less(t, time.Since(started), 30*time.Second)
	require.Less(t, peak-baseline, b2HeapBound, "B2-S-042: payload files stream from disk into bundle.omnpkg.part")
}

// B2-S-042's positive mutation: with the test-only switch that makes the job
// writer buffer the whole bundle in memory, the probe above must FAIL, which is
// what proves the sampler can see the defect in the job path. Nothing on the
// release exposes such a switch, and a test cannot add one to production code.
func TestPackagesB2WholeBufferSwitchTripsTheJobProbe(t *testing.T) {
	t.Fatal("BLOCKED: test-only whole-buffer switch of the export job writer not implemented — required by B2-S-042 " +
		"(with the switch on, TestPackagesB2ReviewAndExportJobStreamWithoutBundleBuffer must fail on the heap bound; test-disputes.md D27 asks for the seam)")
}

package browser

// parity_s038_snapshot_speed_test.go — FR-038 / S-038.1, the measurement row
// of the long-pages group. Oracle: FR-038 ("The description of a 5,000-row
// page takes at most twice as long as Playwright's. The same holds for
// browser_snapshot with find, measured against Playwright's whole
// description. How it is measured: same page, same machine, same run,
// taking turns, at least 5 times each, middle value. It is an acceptance
// measurement, not a time limit in CI") and the S-038.1 row — never the
// snapshot code's own timing.
//
// The row runs only with OMNIPUS_BROWSER_TEST_MEASURE set (like S-037.1) and
// otherwise skips NAMING the gate —
// a deliberate exception to the "never skip" rule, because
// a wall-clock comparison is not a correctness RED and must not run in every
// plain test round.
//
// The Playwright side runs in the SAME RUN, taking turns with ours, driven
// by a small node child that uses the repository's own playwright module and
// the SAME Chrome binary — the spec's "same page, same machine, same run".
// When the module is missing, the row fails loudly naming the paths it
// looked at: a measurement that silently compared against nothing would be
// worse than no measurement.
//
// Planted mistake: a snapshot that re-describes the page per frame or walks
// embedded pages one ask at a time, so the middle value climbs past twice
// Playwright's.

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// parityS038PlaywrightModule finds the repository's playwright module for the
// measurement child, or fails loudly naming where it looked.
func parityS038PlaywrightModule(t *testing.T) string {
	t.Helper()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok, "locating this test file")
	root := filepath.Join(filepath.Dir(thisFile), "..", "..", "..")
	for _, candidate := range []string{
		filepath.Join(root, "node_modules", "playwright"),
		filepath.Join(root, "tests", "e2e", "node_modules", "playwright"),
	} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	t.Fatalf("BLOCKED: the playwright module is missing from %s and from %s — "+
		"FR-038's measurement takes turns with Playwright in the same run "+
		"(S-038.1, OMNIPUS_BROWSER_TEST_MEASURE set), so the measurement "+
		"runner must provide it; the row refuses to measure against nothing",
		filepath.Join(root, "node_modules"), filepath.Join(root, "tests", "e2e", "node_modules"))
	return ""
}

// parityS038ChildScript is the measurement child. `node -e` puts the extra
// arguments at process.argv[1..]: the playwright module, the page's address,
// the Chrome binary. It opens the page once, then answers every "measure"
// line on stdin with one whole-description timing ("pw <ms>") on stdout.
const parityS038ChildScript = `
const { chromium } = require(process.argv[1]);
(async () => {
  const [url, exe] = process.argv.slice(2);
  const browser = await chromium.launch({ executablePath: exe, headless: true });
  const page = await browser.newPage();
  await page.goto(url, { waitUntil: 'load' });
  const readline = require('readline').createInterface({ input: process.stdin });
  for await (const line of readline) {
    if (line.trim() !== 'measure') continue;
    const began = Date.now();
    await page.locator('body').ariaSnapshot();
    process.stdout.write('pw ' + (Date.now() - began) + '\n');
  }
  await browser.close();
})().catch((e) => { console.error('the measurement child failed: ' + ((e && e.message) || e)); process.exit(1); });
`

// TestParity_S038_1_SnapshotAtMostTwicePlaywright — /rows; the description
// and the find snapshot, at least 5 rounds each, taking turns with
// Playwright's whole description; the middle value of ours is at most twice
// Playwright's, both times (spec S-038.1).
func TestParity_S038_1_SnapshotAtMostTwicePlaywright(t *testing.T) {
	if os.Getenv("OMNIPUS_BROWSER_TEST_MEASURE") == "" {
		t.Skip("S-038.1 is the measurement row of FR-038; it runs only with " +
			"OMNIPUS_BROWSER_TEST_MEASURE set")
	}
	registry, _ := parityRegistry(t)
	srv := parityPages(t)
	parityNavigate(t, registry, srv.MainURL("/rows"))

	module := parityS038PlaywrightModule(t)
	chrome := requireBrowserOrFail(t)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	child := exec.Command("node", "-e", parityS038ChildScript, module, srv.MainURL("/rows"), chrome)
	in, err := child.StdinPipe()
	require.NoError(t, err, "the measurement child's stdin; err: %v", err)
	outRaw, err := child.StdoutPipe()
	require.NoError(t, err, "the measurement child's stdout; err: %v", err)
	var errBuf strings.Builder
	child.Stderr = &errBuf
	require.NoError(t, child.Start(), "starting the measurement child; err: %v", err)
	done := make(chan struct{})
	go func() { _ = child.Wait(); close(done) }()
	t.Cleanup(func() {
		_ = child.Process.Kill()
		<-done
	})

	stdin := bufio.NewWriter(in)
	out := bufio.NewScanner(outRaw)

	// measureOurs times one of our snapshots.
	measureOurs := func(args map[string]any) int {
		began := time.Now()
		res := parityExecCtx(t, registry, "browser_snapshot", ctx, args)
		elapsed := time.Since(began)
		require.NotNil(t, res)
		require.False(t, res.IsError, "the snapshot must succeed; got: %s", res.ForLLM)
		return int(elapsed.Milliseconds())
	}
	// measurePlaywright asks the child for one whole-description timing.
	measurePlaywright := func() int {
		_, err := stdin.WriteString("measure\n")
		require.NoError(t, err, "asking the child for a round; err: %v", err)
		require.NoError(t, stdin.Flush(), "flushing the ask; err: %v", err)
		require.True(t, out.Scan(),
			"reading the child's timing; err: %v; child stderr: %s", out.Err(), errBuf.String())
		fields := strings.Fields(out.Text())
		require.Len(t, fields, 2, "the child answers 'pw <ms>'; got: %q", out.Text())
		require.Equal(t, "pw", fields[0], "the child answers 'pw <ms>'; got: %q", out.Text())
		ms, convErr := strconv.Atoi(fields[1])
		require.NoError(t, convErr, "the child's timing; got: %q", out.Text())
		return ms
	}

	// One warm-up round on both sides, so the timed rounds measure steady
	// work and not first-capture costs.
	_ = measureOurs(map[string]any{})
	_ = measurePlaywright()

	const rounds = 5 // at least 5 each, taking turns (spec S-038.1)
	var oursPlain, oursFind, theirs []int
	for i := 0; i < rounds; i++ {
		oursPlain = append(oursPlain, measureOurs(map[string]any{}))
		theirs = append(theirs, measurePlaywright())
		oursFind = append(oursFind, measureOurs(map[string]any{"find": "Invoice 1042"}))
		theirs = append(theirs, measurePlaywright())
	}

	middle := func(durs []int) int {
		sorted := append([]int{}, durs...)
		sort.Ints(sorted)
		return sorted[len(sorted)/2]
	}

	theirsMiddle := middle(theirs)
	require.LessOrEqual(t, middle(oursPlain), 2*theirsMiddle,
		"the description's middle value is at most twice Playwright's (FR-038): ours %d ms, theirs %d ms",
		middle(oursPlain), theirsMiddle)
	require.LessOrEqual(t, middle(oursFind), 2*theirsMiddle,
		"the find snapshot's middle value is at most twice Playwright's (FR-038): ours %d ms, theirs %d ms",
		middle(oursFind), theirsMiddle)
}

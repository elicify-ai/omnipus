package browser

// parity_s002_download_test.go — FR-002 "Download" acceptance tests (spec
// §FR-002, scenarios S-002.1 to S-002.14).
//
// Oracles come from the spec's scenario table:
//   S-002.1  click "Export", wait state:download → downloads/report.csv has
//            exactly the 12 bytes; the result names path and size;
//            read_file opens it
//   S-002.2  an existing report.csv "old" is kept; the new file is
//            "report (1).csv"
//   S-002.3  "Odd name" → the file is in downloads, its name has no / \ : ?
//            and no leading dot; nothing above that folder
//   S-002.4  "Broken" → M-07; no file and no partial file
//   S-002.5  "Huge" → M-08; no file
//   S-002.6  downloads is a link to a folder outside → M-10; the outside
//            folder is empty
//   S-002.7  25 small downloads ended → 20 named, then "5 more"
//   S-002.8  "Slow" is running; the turn ends → nothing in the folder and
//            nothing aside; Chrome runs no download
//   S-002.9  navigate to the download's address → M-11, not an error; after
//            waiting the file is there
//   S-002.10  two agents of one workspace, each with its own folder → the
//            file is in B's folder only
//   S-002.11  the free-space limit above the free space → M-09; no file
//   S-002.12  "Many" → five run, the sixth is cancelled with M-69
//   S-002.13  free space for one of two 400 MB files → M-09 for the second,
//            the first completes
//   S-002.14  a download runs; the program is killed and starts again → the
//            staging folder is empty; the working folder and everything
//            beside it unchanged
//   S-002.15  a link whose address redirects to a file at an address the
//            address protection refuses → M-83 with the host; no file and no
//            partial file
//
// M-07: "the download of \"<name>\" broke off after <n> MB. Nothing was
//        saved."
// M-83: "the address <host> is refused by the address protection. The
//        download of \"<name>\" was cancelled. Nothing was saved."
// M-08: "the download of \"<name>\" is larger than 500 MB and was cancelled.
//        Nothing was saved."
// M-09: "less than 1 GB is free on the disk. The download of \"<name>\" was
//        cancelled."
// M-10: "the folder \"downloads\" leads out of your working folder. Nothing
//        was saved."
// M-11: "the address is a file. Download of \"<name>\" started; wait for it
//        with browser_wait and state \"download\"." (not an error)
// M-69: "5 downloads are already running in this workspace. The download of
//        \"<name>\" was cancelled. Wait with browser_wait and state
//        \"download\", then start it again."
//
// `state: "download"` on browser_wait is NEW (today's wait only waits for an
// element to appear), and the whole downloads-folder machinery of FR-002 is
// NEW. The rows die loudly with BLOCKED naming FR-002 until the state
// exists — never a skip.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// parityDownloadRegistry boots one browser with a stable, inspectable agent
// home and registers the shipped tools against it.
func parityDownloadRegistry(t *testing.T) (*tools.ToolRegistry, *BrowserManager, string) {
	t.Helper()
	return parityDownloadRegistryCfg(t, parityCfg(t))
}

func parityDownloadRegistryCfg(t *testing.T, cfg BrowserConfig) (*tools.ToolRegistry, *BrowserManager, string) {
	t.Helper()
	ssrf := securityCheckerForParity()
	mgr, err := NewBrowserManager(cfg, ssrf)
	require.NoError(t, err)
	mgr.key = testKey
	t.Cleanup(mgr.Shutdown)
	home := t.TempDir()
	registry := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(registry, newFixedResolver(mgr), true, home, true))
	return registry, mgr, home
}

// parityClickAndWait clicks and waits until the download reports completion
// or a terminal refusal, returning that real wait result unchanged.
func parityClickAndWait(t *testing.T, registry *tools.ToolRegistry, url, selector string) *tools.ToolResult {
	t.Helper()
	parityNavigate(t, registry, url)
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": selector})
	require.False(t, res.IsError, "clicking %s must succeed; got: %s", selector, res.ForLLM)
	result, _ := parityWaitDownloadEnd(t, registry, map[string]any{"state": "download"})
	return result
}

// parityListDir lists a directory's entries ("" when absent).
func parityListDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		require.NoError(t, err, "reading %s", dir)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// parityRunningDownloads counts the workspace's downloads whose item still
// counts as running — the exact set the five-running bound reads when it
// decides whether a new download may begin (d carries one workspace's
// downloads). The burst groups gate on it, so a group only goes out when the
// one before has really ended.
func parityRunningDownloads(mgr *BrowserManager) int {
	d := downloadsOf(mgr)
	if d == nil {
		return 0
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, it := range d.items {
		if it.state == downloadRuns {
			n++
		}
	}
	return n
}

// parityOwnTabCtx returns the tab chromedp context of the set the calls'
// own owner addresses — the in-package instrument for presses the TEST
// makes itself, outside the tools (S-002.7's five burst groups; the same
// direct-read shape the wheel rows use for their fps instrument). This
// registry's resolver hands every call owner testOwner, and no takeover is
// recorded, so the calls' set is the testOwner set — the OPERATOR set has
// no entry here and indexing it was a nil dereference (S-002.7).
func parityOwnTabCtx(t *testing.T, mgr *BrowserManager) context.Context {
	t.Helper()
	mgr.mu.Lock()
	defer mgr.mu.Unlock()
	sid := sessionKey(testKey, testOwner)
	se, ok := mgr.sessions[sid]
	require.True(t, ok, "the calls' own tab set (%s) exists", sid)
	require.NotEmpty(t, se.tabs, "the calls' own tab set has a tab")
	return se.tabs[0].ctx
}

// TestParity_S002_1_ExportWaitDownload_ExactTwelveBytes: the 12-byte export
// lands in downloads/report.csv; the wait names path and size; read_file
// opens it (spec S-002.1).
func TestParity_S002_1_ExportWaitDownload_ExactTwelveBytes(t *testing.T) {
	registry, _, home := parityDownloadRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_wait", "state", "FR-002/S-002.1")
	res := parityClickAndWait(t, registry, srv.MainURL("/downloads"), "#export")
	require.NotNil(t, res)
	require.False(t, res.IsError, "waiting for the download must succeed; got: %s", res.ForLLM)

	// The file: exactly the 12 announced bytes.
	data := parityReadFile(t, filepath.Join(home, "downloads", "report.csv"))
	require.Equal(t, browserpages.ExportCSVBody, string(data), "exactly the 12 bytes (spec S-002.1)")

	// The result names path and size; read_file opens it.
	require.Contains(t, res.ForLLM, "report.csv", "the result names the path")
	require.Contains(t, res.ForLLM, "12", "the result names the size")
	rf := tools.NewReadFileTool(home, true, 10<<20) // direct Execute: read_file is the parity anchor, not the tool under test
	// Direct tool.Execute, deliberately (the one allowed shape): rf is not
	// the tool under test but read_file, the spec's parity anchor — the row
	// compares what read_file itself answers for the same path, so it must
	// call that tool object, not drive it through a browser registry.
	rr := rf.Execute(context.Background(), map[string]any{"path": "downloads/report.csv"})
	require.False(t, rr.IsError, "read_file opens the download; got: %s", rr.ForLLM)
}

// TestParity_S002_2_ExistingFileKept_NumberedNext: an existing report.csv
// ("old") stays; the new download is "report (1).csv" (spec S-002.2).
func TestParity_S002_2_ExistingFileKept_NumberedNext(t *testing.T) {
	registry, _, home := parityDownloadRegistry(t)
	srv := parityPages(t)

	dl := filepath.Join(home, "downloads")
	require.NoError(t, os.MkdirAll(dl, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dl, "report.csv"), []byte("old"), 0o644))

	needParam(t, registry, "browser_wait", "state", "FR-002/S-002.2")
	res := parityClickAndWait(t, registry, srv.MainURL("/downloads"), "#export")
	require.False(t, res.IsError, "the download must succeed; got: %s", res.ForLLM)

	old := parityReadFile(t, filepath.Join(dl, "report.csv"))
	require.Equal(t, "old", string(old), "report.csv is still old (spec S-002.2)")
	fresh := parityReadFile(t, filepath.Join(dl, "report (1).csv"))
	require.Equal(t, browserpages.ExportCSVBody, string(fresh), "report (1).csv is the new file")
}

// TestParity_S002_3_OddNameSanitised_NothingAbove: the odd suggested name —
// the saved name carries no / \ : ? and no leading dot, and nothing was
// written above downloads (spec S-002.3).
func TestParity_S002_3_OddNameSanitised_NothingAbove(t *testing.T) {
	registry, _, home := parityDownloadRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_wait", "state", "FR-002/S-002.3")
	res := parityClickAndWait(t, registry, srv.MainURL("/downloads"), "#odd")
	require.False(t, res.IsError, "the download must succeed; got: %s", res.ForLLM)

	names := parityListDir(t, filepath.Join(home, "downloads"))
	require.Len(t, names, 1, "exactly one file was saved")
	saved := names[0]
	require.NotContains(t, saved, "/", "no / in the saved name")
	require.NotContains(t, saved, "\\", "no \\ in the saved name")
	require.NotContains(t, saved, ":", "no : in the saved name (spec S-002.3)")
	require.NotContains(t, saved, "?", "no ? in the saved name (spec S-002.3)")
	require.False(t, strings.HasPrefix(saved, "."), "no leading dot in the saved name")

	// Nothing above that folder: the working folder holds only downloads.
	top := parityListDir(t, home)
	require.Equal(t, []string{"downloads"}, top, "nothing was written above downloads (spec S-002.3)")
}

// TestParity_S002_4_BrokenDownload_M07_NothingSaved: the connection is cut
// after 1 MB — M-07, and neither file nor partial file is in the folder
// (spec S-002.4).
func TestParity_S002_4_BrokenDownload_M07_NothingSaved(t *testing.T) {
	registry, _, home := parityDownloadRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_wait", "state", "FR-002/S-002.4")
	res := parityClickAndWait(t, registry, srv.MainURL("/downloads"), "#broken")
	wantRefusal(t, res, "browser_wait", "broke off after", "Nothing was saved")

	require.Empty(t, parityListDir(t, filepath.Join(home, "downloads")),
		"no file and no partial file in the folder (spec S-002.4)")
}

// TestParity_S002_5_HugeDownload_M08_NothingSaved: the 600 MB announced
// download is cancelled — M-08 and no file (spec S-002.5).
func TestParity_S002_5_HugeDownload_M08_NothingSaved(t *testing.T) {
	registry, _, home := parityDownloadRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_wait", "state", "FR-002/S-002.5")
	res := parityClickAndWait(t, registry, srv.MainURL("/downloads"), "#huge")
	wantRefusal(t, res, "browser_wait", "larger than 500 MB", "Nothing was saved")

	require.Empty(t, parityListDir(t, filepath.Join(home, "downloads")), "no file (spec S-002.5)")
}

// TestParity_S002_6_DownloadsIsALinkOut_M10: when downloads leads outside
// the working folder, nothing is saved there or outside (spec S-002.6).
func TestParity_S002_6_DownloadsIsALinkOut_M10(t *testing.T) {
	registry, _, home := parityDownloadRegistry(t)
	srv := parityPages(t)

	// "downloads is a link to a folder outside": a symlink to a directory
	// beside the working folder.
	outside := filepath.Join(filepath.Dir(home), "omnipus-parity-outside-dl")
	require.NoError(t, os.MkdirAll(outside, 0o755))
	t.Cleanup(func() { _ = os.RemoveAll(outside) })
	require.NoError(t, os.Symlink(outside, filepath.Join(home, "downloads")))

	needParam(t, registry, "browser_wait", "state", "FR-002/S-002.6")
	res := parityClickAndWait(t, registry, srv.MainURL("/downloads"), "#export")
	wantRefusal(t, res, "browser_wait",
		`the folder "downloads" leads out of your working folder`, "Nothing was saved")

	require.Empty(t, parityListDir(t, outside), "the outside folder is empty (spec S-002.6)")
}

// TestParity_S002_7_Burst25_Named20ThenFiveMore: after 25 ended downloads,
// the next browser call names 20 and then "5 more" (spec S-002.7).
//
// The 25 are pressed in FIVE GROUPS OF FIVE, each group only after the one
// before is saved, and outside the tools (direct Chrome evaluate: Chrome starts
// only a few programmatic downloads per go, and more
// than 5 at once would earn the M-69 five-running bound before the burst is
// out). One browser_wait at the end names all that ended since the last
// wait — including any a tool result has named already (wording settled by
// S-002.7).
func TestParity_S002_7_Burst25_Named20ThenFiveMore(t *testing.T) {
	registry, mgr, home := parityDownloadRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_wait", "state", "FR-002/S-002.7")
	parityNavigate(t, registry, srv.MainURL("/downloads"))

	// The tab to press the groups in, reached the in-package way (the
	// pressing is the test's own doing, not a tool call).
	ctx := parityOwnTabCtx(t, mgr)

	dl := filepath.Join(home, "downloads")
	for group := 1; group <= 5; group++ {
		// Chrome starts only about ten automatic downloads per page load and
		// silently blocks the rest in headless: one measured run saved exactly groups 1
		// and 2 (ten files) and group 3's never started. A fresh page load
		// resets that count, so every group is pressed on its own load.
		if group > 1 {
			if _, err := chromedp.Run(ctx, chromedp.Reload()); err != nil {
				t.Fatalf("reloading the page before group %d: %v", group, err)
			}
		}
		_, err := chromedp.Run(ctx, chromedp.Evaluate[chromedp.Void](
			fmt.Sprintf("burstGroup(%d)", group)))
		require.NoError(t, err,
			"pressing burst group %d", group)
		// This group's five end and are saved before the next group goes.
		// The gate is the same set the five-running bound reads: the file
		// lands on disk before the download item's state follows it, so
		// gating on the files alone pressed the next group into the bound,
		// its sixth download was cancelled, and a cancelled one never lands.
		require.Eventually(t, func() bool {
			return len(parityListDir(t, dl)) >= group*5 && parityRunningDownloads(mgr) == 0
		}, 15*time.Second, 200*time.Millisecond,
			"group %d's five downloads are saved and ended before the next group", group)
	}

	// One wait names them: 20 named, then "5 more" (spec S-002.7).
	res := parityExec(t, registry, "browser_wait",
		map[string]any{"state": "download"})
	require.False(t, res.IsError, "waiting must collect the ended downloads; got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "5 more", "the result says 5 more (spec S-002.7)")
	require.Equal(t, 20, strings.Count(res.ForLLM, "burst-"),
		"exactly 20 downloads are named; got: %s", res.ForLLM)
	require.Len(t, parityListDir(t, dl), 25,
		"all 25 files are in downloads")
}

// TestParity_S002_8_TurnEndsDuringDownload_NothingSaved: while "Slow" runs,
// the turn ENDS (mgr.EndTurn — the real turn-end, not a cancelled call) —
// nothing in the working folder, nothing in the staging
// folder, and the page's server sees the connection end well before the
// 30 s stream is over (spec S-002.8).
func TestParity_S002_8_TurnEndsDuringDownload_NothingSaved(t *testing.T) {
	registry, mgr, home := parityDownloadRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_wait", "state", "FR-002/S-002.8")
	parityNavigate(t, registry, srv.MainURL("/downloads"))
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#slow"})
	require.False(t, res.IsError, "clicking Slow must succeed; got: %s", res.ForLLM)

	// The turn ends while Slow runs.
	mgr.EndTurn(parityTurnID)

	// The page's server sees the connection end well before 30 s: the
	// slow.csv handler records "download-ended" with its elapsed time when
	// the request context dies.
	var ends []browserpages.Record
	require.Eventually(t, func() bool {
		ends = srv.Of("download-ended")
		return len(ends) >= 1
	}, 15*time.Second, 200*time.Millisecond,
		"the page's server saw the connection end (spec S-002.8)")
	require.Less(t, ends[0].Num("elapsed_ms"), float64(25*time.Second/time.Millisecond),
		"the connection ends well before the 30 s stream is over (spec S-002.8); got %v ms",
		ends[0].Num("elapsed_ms"))

	// Nothing in the working folder — no downloads folder, no file, nothing
	// aside — and nothing in the staging folder of the browser's profile.
	require.Empty(t, parityListDir(t, home),
		"nothing in the working folder and nothing aside (spec S-002.8)")
	staging := filepath.Join(mgr.cfg.ProfileDir, "omnipus-downloads")
	require.Empty(t, parityListDir(t, staging),
		"nothing left in the staging folder (spec S-002.8)")
}

// TestParity_S002_9_NavigateToFileAddress_M11: navigating to a file address
// starts its download — M-11, NOT an error; after waiting the file is there
// (spec S-002.9).
func TestParity_S002_9_NavigateToFileAddress_M11(t *testing.T) {
	registry, _, home := parityDownloadRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_wait", "state", "FR-002/S-002.9")
	res := parityExec(t, registry, "browser_navigate",
		map[string]any{"url": srv.MainURL("/dl/report.csv")})
	require.NotNil(t, res)
	require.False(t, res.IsError, "M-11 is not an error (spec S-002.9); got: %s", res.ForLLM)
	require.Contains(t, res.ForLLM, "the address is a file", "M-11's opening (spec S-002.9)")
	require.Contains(t, res.ForLLM, `browser_wait`, "M-11 names the wait")

	res, _ = parityWaitDownloadEnd(t, registry, map[string]any{"state": "download"})
	require.False(t, res.IsError, "the wait succeeds; got: %s", res.ForLLM)
	data := parityReadFile(t, filepath.Join(home, "downloads", "report.csv"))
	require.Equal(t, browserpages.ExportCSVBody, string(data), "after waiting the file is there")
}

// TestParity_S002_10_TwoAgentsOwnFolders_BOnly: two agents of one workspace,
// each with its own folder — the file lands in B's folder only (spec
// S-002.10).
func TestParity_S002_10_TwoAgentsOwnFolders_BOnly(t *testing.T) {
	srv := parityPages(t)

	ssrf := securityCheckerForParity()
	mgr, err := NewBrowserManager(parityCfg(t), ssrf)
	require.NoError(t, err)
	mgr.key = testKey
	t.Cleanup(mgr.Shutdown)

	ownerA, err := TabOwnerSession("parity-agent-a-2306")
	require.NoError(t, err)
	ownerB, err := TabOwnerSession("parity-agent-b-2306")
	require.NoError(t, err)
	homeA := t.TempDir()
	homeB := t.TempDir()
	regA := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(regA, &fixedResolver{mgr: mgr, key: testKey, owner: ownerA}, true, homeA, true))
	regB := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(regB, &fixedResolver{mgr: mgr, key: testKey, owner: ownerB}, true, homeB, true))

	needParam(t, regB, "browser_wait", "state", "FR-002/S-002.10")

	// Each agent navigates its OWN tab first (each agent's own tab set has
	// held its page since the #695 turn sets — an agent B that only clicks
	// would click into a tab with no page open; S-002.10).
	resA := parityExec(t, regA, "browser_navigate",
		map[string]any{"url": srv.MainURL("/downloads")})
	require.False(t, resA.IsError, "agent A opened the page; got: %s", resA.ForLLM)
	resB := parityExec(t, regB, "browser_navigate",
		map[string]any{"url": srv.MainURL("/downloads")})
	require.False(t, resB.IsError, "agent B opened the page in its own tab; got: %s", resB.ForLLM)
	resB = parityExec(t, regB, "browser_click",
		map[string]any{"selector": "#export"})
	require.False(t, resB.IsError, "agent B clicked Export; got: %s", resB.ForLLM)
	resB, _ = parityWaitDownloadEnd(t, regB, map[string]any{"state": "download"})
	require.False(t, resB.IsError, "agent B's wait succeeds; got: %s", resB.ForLLM)

	// The file is in B's folder only.
	require.FileExists(t, filepath.Join(homeB, "downloads", "report.csv"), "B's folder has the file")
	require.Empty(t, parityListDir(t, filepath.Join(homeA, "downloads")),
		"A's folder has nothing (spec S-002.10)")
}

// TestParity_S002_11_FreeSpaceLimitAboveFree_M09: the free space sits just
// under the 1 GB margin — the download is cancelled with M-09 and no file is
// saved (spec S-002.11). The free-space reading is set through its seam
// (omnpkg.SetFreeBytesForTest): 1 GiB − 1.
func TestParity_S002_11_FreeSpaceLimitAboveFree_M09(t *testing.T) {
	registry, _, home := parityDownloadRegistry(t)
	srv := parityPages(t)

	// The account reads free bytes fresh at every admission (omnpkg
	// ledger.go): 1 GiB − 1 is below the margin, so any download is refused.
	restore := omnpkg.SetFreeBytesForTest(func(string) (int64, error) {
		return 1<<30 - 1, nil
	})
	t.Cleanup(restore)

	needParam(t, registry, "browser_wait", "state", "FR-002/S-002.11")
	res := parityClickAndWait(t, registry, srv.MainURL("/downloads"), "#export")
	wantRefusal(t, res, "browser_wait",
		"less than 1 GB is free on the disk", "was cancelled")
	require.Empty(t, parityListDir(t, filepath.Join(home, "downloads")),
		"no file (spec S-002.11)")
}

// TestParity_S002_12_Many_SixthCancelledWithM69: six downloads at once —
// five run, the sixth is cancelled with M-69 (spec S-002.12). The wait
// carries timeout_ms: the five 4 MB downloads take a few seconds each
// (the default 8 s wait is not the row's bound).
func TestParity_S002_12_Many_SixthCancelledWithM69(t *testing.T) {
	registry, _, home := parityDownloadRegistry(t)
	srv := parityPages(t)

	needParam(t, registry, "browser_wait", "state", "FR-002/S-002.12")
	parityNavigate(t, registry, srv.MainURL("/downloads"))
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#many"})
	require.False(t, res.IsError, "clicking Many must succeed; got: %s", res.ForLLM)

	// Five run; the sixth is cancelled with M-69.
	var answers string
	res, answers = parityWaitDownloadEnd(t, registry,
		map[string]any{"state": "download", "timeout_ms": 60000})
	require.False(t, res.IsError, "the five downloads end; got: %s", res.ForLLM)
	require.Contains(t, answers, "5 downloads are already running in this workspace",
		"M-69's opening appears in the actual wait answers (spec S-002.12)")
	require.Len(t, parityListDir(t, filepath.Join(home, "downloads")), 5,
		"exactly the five downloads were saved")
}

// TestParity_S002_13_TwoBigFiles_SpaceForOne_M09ForSecond: the free space
// admits one of the two 400 MB downloads — the first completes, the second
// is cancelled with M-09 (spec S-002.13). The seam's number is H's formula:
// 1 GiB + 500 MiB minus the bytes already lying in the staging folder and
// downloads/, because the ledger's account expects written bytes to be gone
// from the free space it reads fresh (omnpkg ledger.go).
func TestParity_S002_13_TwoBigFiles_SpaceForOne_M09ForSecond(t *testing.T) {
	registry, mgr, home := parityDownloadRegistry(t)
	srv := parityPages(t)

	dl := filepath.Join(home, "downloads")
	staging := filepath.Join(mgr.cfg.ProfileDir, "omnipus-downloads")
	dirSize := func(dir string) int64 {
		var total int64
		entries, err := os.ReadDir(dir)
		if err != nil {
			return 0
		}
		for _, e := range entries {
			if info, err := e.Info(); err == nil && !e.IsDir() {
				total += info.Size()
			}
		}
		return total
	}
	restore := omnpkg.SetFreeBytesForTest(func(string) (int64, error) {
		return 1<<30 + 500<<20 - dirSize(staging) - dirSize(dl), nil
	})
	t.Cleanup(restore)

	needParam(t, registry, "browser_wait", "state", "FR-002/S-002.13")

	// Big A is admitted and completes (400 MiB of zeros take seconds).
	res := parityClickAndWait(t, registry, srv.MainURL("/downloads"), "#big-a")
	require.False(t, res.IsError, "the first download completes; got: %s", res.ForLLM)
	require.Eventually(t, func() bool {
		info, err := os.Stat(filepath.Join(dl, "big-a.csv"))
		return err == nil && info.Size() == browserpages.BigAnnouncedBytes
	}, 20*time.Second, 200*time.Millisecond,
		"the first download completed with its full 400 MB")

	// Big B finds no room for a second 400 MB file — M-09.
	res = parityClickAndWait(t, registry, srv.MainURL("/downloads"), "#big-b")
	wantRefusal(t, res, "browser_wait",
		"less than 1 GB is free on the disk", "was cancelled")

	names := parityListDir(t, dl)
	require.Len(t, names, 1, "only the first download was saved")
	require.Equal(t, "big-a.csv", names[0], "the first completes, the second is cancelled (spec S-002.13)")
}

// TestParity_S002_14_KillAndRestart_StagingEmpty_HomeUnchanged: a download
// runs, the program is killed and starts again — the staging folder is
// empty; the working folder and everything beside it are unchanged (spec
// S-002.14).
func TestParity_S002_14_KillAndRestart_StagingEmpty_HomeUnchanged(t *testing.T) {
	// The profile lies where the program keeps those of its workspaces.
	installed := t.TempDir()
	cfg := parityCfgProfile(t, filepath.Join(installed, "browser", "profiles", testKey.ProfileSegment()))
	registry, mgr, home := parityDownloadRegistryCfg(t, cfg)
	srv := parityPages(t)

	needParam(t, registry, "browser_wait", "state", "FR-002/S-002.14")
	parityNavigate(t, registry, srv.MainURL("/downloads"))
	res := parityExec(t, registry, "browser_click",
		map[string]any{"selector": "#slow"})
	require.False(t, res.IsError, "clicking Slow must succeed; got: %s", res.ForLLM)

	// Markers beside the downloads folder: the working folder and everything
	// beside it stay unchanged across the kill.
	marker := filepath.Join(home, "marker.txt")
	require.NoError(t, os.WriteFile(marker, []byte("keep"), 0o644))
	sibling := filepath.Join(filepath.Dir(home), "omnipus-parity-sibling.txt")
	require.NoError(t, os.WriteFile(sibling, []byte("keep"), 0o644))
	t.Cleanup(func() { _ = os.Remove(sibling) })

	// Kill the browser, then start again (a fresh manager on the same
	// profile and the same home). A killed program doesn't tidy up, so what the
	// browser had written by then is put back after the shutdown.
	staging := downloadsOf(mgr).staging
	left := map[string][]byte{}
	require.Eventually(t, func() bool {
		for _, name := range parityListDir(t, staging) {
			if content, err := os.ReadFile(filepath.Join(staging, name)); err == nil {
				left[name] = content
			}
		}
		return len(left) > 0
	}, 10*time.Second, 50*time.Millisecond, "the browser has begun to write the file")
	mgr.Shutdown()
	require.NoError(t, os.MkdirAll(staging, 0o700))
	for name, content := range left {
		require.NoError(t, os.WriteFile(filepath.Join(staging, name), content, 0o600))
	}
	require.Empty(t, NewBrowserPool(installed, cfg).ReconcileMarkers())
	require.Empty(t, parityListDir(t, staging), "the staging folder is empty after the start (spec S-002.14)")
	ssrf := securityCheckerForParity()
	mgr2, err := NewBrowserManager(parityCfgProfile(t, parityProfileOf(t, mgr)), ssrf)
	require.NoError(t, err)
	mgr2.key = testKey
	t.Cleanup(mgr2.Shutdown)
	registry2 := tools.NewToolRegistry()
	require.NoError(t, RegisterTools(registry2, newFixedResolver(mgr2), true, home, true))

	// The working folder holds only what was there before: downloads (now empty of
	// files) and the marker.
	time.Sleep(2 * time.Second)
	require.NoFileExists(t, filepath.Join(home, "downloads", "slow.csv"),
		"the running download left nothing in downloads")
	content := parityReadFile(t, marker)
	require.Equal(t, "keep", string(content), "the working folder is unchanged (spec S-002.14)")
	require.FileExists(t, sibling, "everything beside the working folder is unchanged")
}

// parityProfileOf reads the manager's profile directory (the kill/restart
// row restarts on the same profile).
func parityProfileOf(t *testing.T, mgr *BrowserManager) string {
	t.Helper()
	p := mgr.cfg.ProfileDir
	require.NotEmpty(t, p, "the manager carries its profile directory")
	return p
}

// TestParity_S002_15_RedirectedLinkToRefusedFile_M83: a link whose address
// redirects to a file at an address that the address protection refuses;
// clicking it and then waiting is refused with M-83, naming the host, and
// no file and no partial file stays (spec S-002.15).
//
// The page sits on the loopback the checker admits (127.0.0.1); the redirect
// target is the OTHER loopback address, ::1, which the same protection
// refuses (it is not on the allowlist) while being a real loopback address
// this test can answer on BOTH systems — the whole 127/8 range beyond .1
// binds on Linux only, so the refused file answers on [::1] (the Mac
// cannot assign 127.0.0.2). The download really begins before it is
// cancelled, the way a person's click would reach it.
func TestParity_S002_15_RedirectedLinkToRefusedFile_M83(t *testing.T) {
	registry, mgr, home := parityDownloadRegistry(t)

	// The file the redirect points at: a real answering endpoint on the
	// refused loopback address.
	fileMux := http.NewServeMux()
	fileMux.HandleFunc("/refused.csv", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Disposition", `attachment; filename="refused.csv"`)
		_, _ = w.Write([]byte("never saved\n"))
	})
	ln, err := net.Listen("tcp", "[::1]:0")
	require.NoError(t, err, "this device must answer on the refused loopback address ::1")
	fileSrv := &http.Server{Handler: fileMux}
	go func() { _ = fileSrv.Serve(ln) }()
	t.Cleanup(func() { _ = fileSrv.Close() })
	refused := fmt.Sprintf("http://[::1]:%d/refused.csv", portOf(t, ln))

	// The page: one link whose address redirects to the refused file.
	pageMux := http.NewServeMux()
	pageMux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><html><body><a id="go" href="/go">export</a></body></html>`)
	})
	pageMux.HandleFunc("/go", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, refused, http.StatusFound)
	})
	page := httptest.NewServer(pageMux)
	t.Cleanup(page.Close)

	parityNavigate(t, registry, page.URL)
	res := parityExec(t, registry, "browser_click", map[string]any{"selector": "#go"})
	require.False(t, res.IsError, "clicking the link must succeed; got: %s", res.ForLLM)

	res, _ = parityWaitDownloadEnd(t, registry, map[string]any{"state": "download"})
	wantRefusal(t, res, "browser_wait",
		"the address ::1 is refused by the address protection",
		"The download of \"refused.csv\" was cancelled. Nothing was saved.")

	// No file and no partial file: nothing in the working folder's downloads
	// and nothing in the browser profile's staging folder.
	require.Empty(t, parityListDir(t, filepath.Join(home, "downloads")),
		"the cancelled download left no file in downloads (spec S-002.15)")
	require.Empty(t, parityListDir(t, filepath.Join(mgr.cfg.ProfileDir, "omnipus-downloads")),
		"the cancelled download left no partial file in the staging folder (spec S-002.15)")
}

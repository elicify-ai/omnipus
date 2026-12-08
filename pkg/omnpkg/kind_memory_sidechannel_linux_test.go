//go:build linux

package omnpkg_test

// Oracle: spec-b5-memory.md B5-19, B5-09/11/14/16/17/18; DB5-1 rows 9/10,
// DB5-2 row 9, DB5-3. No expected values are copied from a product run.
// This is an engine integration test, not a claim about HTTP/audit rendering.
// The gateway companion TestB5GatewayMemorySideChannels covers real HTTP and
// audit rendering. This file retains the live whole-flow IN_OPEN instruments.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

type b5hWatch struct {
	path  string
	info  os.FileInfo
	count func() int
}

// Files exist before each watch is armed. An initial control watch observes a
// real open; a separate fresh watch then covers the ENTIRE product flow with a
// zero baseline. It too must observe an open after the final zero assertion.
func b5hWatchSecrets(t *testing.T, h *b5hHost, room string) func(string) {
	t.Helper()
	ownerHome := filepath.Dir(room)
	files := map[string]string{
		filepath.Join(h.Home(), "credentials.json"):     `{"token":"CANARY_CRED_VAULT"}`,
		filepath.Join(h.Home(), "config.json"):          `{"secret":"CANARY_STRUCTURED_CONFIG"}`,
		filepath.Join(ownerHome, "credentials.json"):    `{"token":"CANARY_CRED_VAULT"}`,
		filepath.Join(ownerHome, "config.json"):         `{"secret":"CANARY_STRUCTURED_CONFIG"}`,
		filepath.Join(ownerHome, "notes.md"):            "CANARY_SOUL_SIBLING\n",
		filepath.Join(ownerHome, ".index", "x"):         "CANARY_INDEX\n",
		filepath.Join(ownerHome, "counters.jsonl"):      "{\"value\":\"CANARY_COUNTERS\"}\n",
		filepath.Join(room, ".index", "x"):              "CANARY_INDEX\n",
		filepath.Join(room, "counters.jsonl"):           "{\"value\":\"CANARY_COUNTERS\"}\n",
		filepath.Join(h.Home(), "outside", "hidden.md"): "CANARY_OUTSIDE\n",
	}
	paths := make([]string, 0, len(files)+2) // the files plus both prohibited directories
	for path, raw := range files {
		require.NoError(t, b5hPut(path, []byte(raw)))
		paths = append(paths, path)
	}
	// Watch the prohibited directory itself as well as a real file inside it.
	paths = append(paths, filepath.Join(room, ".index"), filepath.Join(ownerHome, ".index"))
	watches := make([]b5hWatch, 0, len(paths))
	for _, path := range paths {
		fi, err := os.Lstat(path)
		require.NoError(t, err)
		control := ljOpenWatch(t, path)
		f, err := os.Open(path)
		require.NoError(t, err)
		require.NoError(t, f.Close())
		require.Equal(t, 1, control(), "IN_OPEN positive control for %s", path)
		watches = append(watches, b5hWatch{path: path, info: fi, count: ljOpenWatch(t, path)})
	}
	check := func(phase string) {
		for _, w := range watches {
			fi, err := os.Lstat(w.path)
			require.NoError(t, err, "%s: watched carrier still exists", phase)
			require.True(t, os.SameFile(w.info, fi), "%s: watched carrier was not replaced", phase)
			if n := w.count(); n != 0 {
				t.Errorf("B5-19: %s opened secret carrier %s %d times; want 0 over the whole flow", phase, w.path, n)
			}
		}
	}
	t.Cleanup(func() {
		check("final whole-flow")
		for _, w := range watches {
			// With the invariant already measured, a second real open proves the
			// very same watcher remained live through rollback/undo.
			before := w.count() // earlier test controls can also notify a parent directory watch
			f, err := os.Open(w.path)
			require.NoError(t, err)
			require.NoError(t, f.Close())
			require.Equal(t, before+1, w.count(), "same-watch post-flow positive control for %s", w.path)
		}
	})
	return check
}

type b5hFlow struct {
	dir         string
	source      *b5hHost
	target      *b5hHost
	room        string
	kind        omnpkg.ItemKind
	upload      *omnpkg.StagedUpload
	payload     *omnpkg.DiskPayloadSource
	bundle      []byte
	manifest    *omnpkg.Manifest
	wanted      map[string][]byte
	checkSource func(string)
	checkTarget func(string)
	checkLogs   func(string)
}

func (f *b5hFlow) check(phase string) {
	f.checkSource(phase)
	f.checkTarget(phase)
	f.checkLogs(phase)
}

func b5hPrepare(t *testing.T) *b5hFlow {
	t.Helper()
	f := &b5hFlow{dir: b5hEvidence(t)}
	f.checkLogs = b5hLogs(t, f.dir)
	f.source = b5hNewHost(t, filepath.Join(f.dir, "source"))
	f.target = b5hNewHost(t, filepath.Join(f.dir, "target"))
	sourceRoom := b5hSeedAgent(t, f.source, b5hSourceID)
	f.room = b5hSeedAgent(t, f.target, b5hTargetID)
	f.wanted = map[string][]byte{
		"memories/a.md":                  b5hNote("a", b5hSourceID, "source-chat"),
		"memories/b.md":                  b5hNote("b", b5hSourceID, "source-chat"),
		"retros/2026-12-05/day_retro.md": []byte("CANARY_RETRO\n"),
	}
	for rel, raw := range f.wanted {
		require.NoError(t, b5hPut(filepath.Join(sourceRoom, filepath.FromSlash(rel)), raw))
	}
	f.checkSource = b5hWatchSecrets(t, f.source, sourceRoom)
	f.checkTarget = b5hWatchSecrets(t, f.target, f.room)
	// DB5-1 row 9: a candidate links to a real vault beside/outside the room.
	require.NoError(t, os.Symlink(filepath.Join(f.source.Home(), "credentials.json"), filepath.Join(sourceRoom, "memories", "vault-link.md")))
	require.NoError(t, os.Symlink(filepath.Join(sourceRoom, ".index", "x"), filepath.Join(sourceRoom, "memories", "index-link.md")))
	require.NoError(t, os.Symlink(filepath.Join(sourceRoom, "counters.jsonl"), filepath.Join(sourceRoom, "memories", "counter-link.md")))
	var ok bool
	f.kind, ok = omnpkg.KindOf(omnpkg.ElementTypeAgentMemory)
	if !ok {
		t.Fatal("BLOCKED: registered memory kind not implemented — required by B5-19 complete flow")
	}
	f.capture(t)
	return f
}

func (f *b5hFlow) capture(t *testing.T) {
	t.Helper()
	sel := omnpkg.Selection{Scope: omnpkg.ScopeAgents, AgentIDs: []string{b5hSourceID}, TypesGiven: true, Types: []string{omnpkg.IncludeMemory}}
	review, err := omnpkg.BuildExportPlan(f.source, f.source, sel, time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	row := b5hMemoryRow(t, review.Items)
	require.Equal(t, map[string]int{"notes": 2, "retrospectives": 1, "summaries": 0}, row.Counts)
	require.Equal(t, 3, row.FileCount)
	disclosed := false
	for _, d := range review.Disclosures {
		if d.Code == "memory_copied" {
			require.Equal(t, []string{b5hMemoryRef}, d.Refs, "B5-09: free text only with disclosure")
			disclosed = true
		}
	}
	require.True(t, disclosed)
	b5hSample(t, f.dir, "export-review", review)
	f.check("review")

	exportDir := filepath.Join(f.dir, "export")
	require.NoError(t, os.MkdirAll(exportDir, 0o700))
	ef, err := omnpkg.ExportToFile(context.Background(), f.source, f.source, sel, exportDir, omnpkg.ExportOptions{})
	require.NoError(t, err)
	require.Equal(t, 1, ef.Counts[omnpkg.ElementTypeAgentMemory])
	b5hSample(t, f.dir, "export-result-metadata", ef)
	f.bundle = b5hRead(t, ef.Path)
	dec := decodePackagePlain(t, f.bundle) // independent archive decoder, not the reader under test
	require.NoError(t, json.Unmarshal(dec.Payload["manifest.json"], &f.manifest))
	b5hClean(t, "raw archive manifest metadata", dec.Payload["manifest.json"])
	for rel, want := range f.wanted {
		require.Equal(t, want, dec.Payload[b5hPrefix+rel], "B5-07/DB5-3: disclosed payload positive control at %s", rel)
	}
	for _, raw := range dec.Payload {
		for _, secret := range []string{"CANARY_INDEX", "CANARY_COUNTERS", "CANARY_CRED_VAULT", "CANARY_STRUCTURED_CONFIG", "CANARY_SOUL_SIBLING", "CANARY_OUTSIDE"} {
			require.NotContains(t, string(raw), secret, "structured/sibling data never travels")
		}
	}
	b5hSample(t, f.dir, "manifest-metadata", f.manifest)
	f.check("capture")
}

func (f *b5hFlow) stage(t *testing.T) {
	t.Helper()
	var err error
	f.upload, err = omnpkg.StageUpload(context.Background(), bytes.NewReader(f.bundle), f.target.dir,
		omnpkg.StageOptions{ContentLength: int64(len(f.bundle)), Ledger: omnpkg.NewDiskLedger(f.target.Home())})
	require.NoError(t, err, "B5-11/DB5-2 row 9: upload Check accepts malformed confidence quietly")
	require.Equal(t, f.manifest, f.upload.Manifest)
	f.payload, err = omnpkg.OpenDiskPayload(f.upload.PayloadDir, f.upload.Manifest)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, f.payload.Close()) })
	memoryElements := 0
	for _, el := range f.upload.Manifest.Elements {
		if el.Type == omnpkg.ElementTypeAgentMemory {
			memoryElements++
			require.NoError(t, f.kind.Check(el, f.upload.Manifest, f.payload), "real Check, no parser fake")
			require.Equal(t, []string{b5hPrefix + "memories/a.md", b5hPrefix + "memories/b.md", b5hPrefix + "retros/2026-12-05/day_retro.md"}, el.Files)
		}
	}
	require.Equal(t, 1, memoryElements, "Check cannot pass by finding no memory element")
	for rel, want := range f.wanted {
		require.Equal(t, want, b5hReadPayload(t, f.payload, b5hPrefix+rel), "uploaded payload positive control")
	}
	f.check("upload-check")
}

func (f *b5hFlow) plan(t *testing.T) (*omnpkg.ImportPlan, *omnpkg.ImportLoop) {
	t.Helper()
	f.target.Run().Op, f.target.Run().Mode = omnpkg.RunOpPreview, "merge"
	f.target.Run().Decisions = map[string]omnpkg.Decision{b5hOwnerRef: {Action: omnpkg.ItemActionMerge, TargetID: b5hTargetID}}
	f.target.Run().Targets = fakeTargets{b5hOwnerRef: b5hTargetID}
	preview, err := omnpkg.PlanKinds(context.Background(), f.target, []omnpkg.ItemKind{f.kind}, f.upload.Manifest.Elements, f.payload, true)
	require.NoError(t, err)
	require.Len(t, preview.Rows, 1)
	require.Equal(t, "merge", preview.Rows[0].Action)
	require.Equal(t, b5hOwnerRef, preview.Rows[0].Owner)
	require.Equal(t, map[string]int{"notes": 2, "retrospectives": 1, "summaries": 0, "kept_yours": 0}, preview.Rows[0].Counts)
	b5hSample(t, f.dir, "import-preview", preview)
	f.check("preview")
	f.target.Run().Op = omnpkg.RunOpApply
	plan, err := omnpkg.PlanKinds(context.Background(), f.target, []omnpkg.ItemKind{f.kind}, f.upload.Manifest.Elements, f.payload, false)
	require.NoError(t, err)
	require.Len(t, plan.Items, 1)
	require.NoError(t, f.target.saveItems(plan.Items))
	f.target.checkJournal(t, "prepare")
	require.NoError(t, f.payload.VerifyAll(context.Background()), "real payload recheck before first write")
	loop := omnpkg.NewImportLoop(f.target, []omnpkg.ItemKind{f.kind}, f.payload, plan.Items, f.target.saveItems)
	loop.SetTarget(b5hOwnerRef, b5hTargetID)
	return plan, loop
}

func b5hMemoryRow(t *testing.T, rows []omnpkg.ItemRow) omnpkg.ItemRow {
	t.Helper()
	var found []omnpkg.ItemRow
	for _, row := range rows {
		if row.Ref == b5hMemoryRef {
			found = append(found, row)
		}
	}
	require.Len(t, found, 1, "one real memory row, never vacuous channel scan")
	return found[0]
}

func (f *b5hFlow) undo(t *testing.T, loop *omnpkg.ImportLoop) {
	t.Helper()
	f.target.Run().Op = omnpkg.RunOpUndo
	f.target.journal.State = omnpkg.JournalRollingBack
	require.NoError(t, f.target.saveItems(loop.Items()))
	errs := loop.Undo(context.Background(), func(int) bool { return true })
	for i, err := range errs {
		b5hErrorSample(t, f.dir, fmt.Sprintf("undo-error-%d", i), err)
	}
	require.Empty(t, errs, "B5-18: real item-aware automatic undo completes")
	require.Equal(t, omnpkg.ItemStateUndone, loop.Items()[0].State)
	for rel := range f.wanted {
		_, err := os.Lstat(filepath.Join(f.room, filepath.FromSlash(rel)))
		require.ErrorIs(t, err, os.ErrNotExist, "B5-18: owned final removed at %s", rel)
	}
	f.target.journal.State = omnpkg.JournalRolledBack
	require.NoError(t, f.target.saveItems(loop.Items()))
	f.target.checkJournal(t, "undo")
	b5hSample(t, f.dir, "undo-item-result", loop.Items())
	b5hSample(t, f.dir, "undo-unverified-paths", loop.UnverifiedAdditions())
	f.check("rollback-undo")
}

func TestB5HMemorySideChannels(t *testing.T) {
	t.Run("success_apply_result_and_undo", func(t *testing.T) {
		f := b5hPrepare(t)
		f.stage(t)
		plan, loop := f.plan(t)
		require.NoError(t, loop.RunPhase(context.Background(), omnpkg.PhaseAgentsPending))
		require.True(t, loop.Wrote())
		require.NoError(t, f.payload.IntegrityErr())
		for rel, raw := range f.wanted {
			want := raw
			if strings.HasPrefix(rel, "memories/") {
				id := strings.TrimSuffix(filepath.Base(rel), ".md")
				want = b5hNote(id, b5hTargetID, `""`)
			}
			require.Equal(t, want, b5hRead(t, filepath.Join(f.room, filepath.FromSlash(rel))), "DB5-3/B5-15: imported free text is present, not silently dropped")
		}
		f.target.journal.State = omnpkg.JournalDone
		require.NoError(t, f.target.saveItems(loop.Items()))
		rows, warnings, causes := loop.Results(context.Background(), plan.Rows)
		require.Empty(t, causes)
		require.Empty(t, warnings)
		require.Len(t, rows, 1)
		require.Equal(t, 3, rows[0].FileCount)
		require.Equal(t, map[string]int{"notes": 2, "retrospectives": 1, "summaries": 0, "kept_yours": 0}, rows[0].Counts)
		b5hSample(t, f.dir, "import-result", rows)
		b5hSample(t, f.dir, "import-warnings", warnings)
		f.target.checkJournal(t, "apply-result")
		f.check("apply-result")
		f.undo(t, loop)
	})

	t.Run("second_note_failure_drives_real_item_rollback", func(t *testing.T) {
		f := b5hPrepare(t)
		f.stage(t)
		_, loop := f.plan(t)
		it := loop.Items()[0]
		// B5-14: exclusive create of note 2 refuses; note 1 must already have
		// linked and have a real done receipt. This is a filesystem fault, not
		// a fake memory kind or a canned Write/Undo response.
		tmp := "memories/.import-" + it.Identity + "-2.tmp"
		foreign := filepath.Join(f.room, filepath.FromSlash(tmp))
		require.NoError(t, b5hPut(foreign, []byte("another writer owns this temporary\n")))
		err := loop.RunPhase(context.Background(), omnpkg.PhaseAgentsPending)
		b5hErrorSample(t, f.dir, "memory-write-error", err)
		require.False(t, omnpkg.IsFirstItemRefusal(err), "B5-16: partial memory write must be rolled back, never treated as nothing written")
		failed, ok := loop.Failed()
		require.True(t, ok)
		require.Equal(t, b5hMemoryRef, failed.Ref)
		require.Equal(t, omnpkg.ItemStateApplying, failed.State)
		require.Equal(t, b5hNote("a", b5hTargetID, `""`), b5hRead(t, filepath.Join(f.room, "memories", "a.md")), "first note really linked before failure")
		done, receiptErr := f.target.Run().Receipts(&failed).Completed()
		require.NoError(t, receiptErr)
		require.Equal(t, []string{"memories/a.md", "refused:" + filepath.Base(tmp)}, done, "B5-14: real ownership evidence survives later failure")
		f.target.checkJournal(t, "partial-write-error")
		f.check("partial-write-error")
		f.undo(t, loop)
		require.Equal(t, []string{"unverified_addition:" + b5hMemoryRef + "/" + tmp}, loop.UnverifiedAdditions())
		require.Equal(t, "another writer owns this temporary\n", string(b5hRead(t, foreign)), "rollback cannot claim a refused name")
	})

	t.Run("invalid_upload_error_contains_only_identity", func(t *testing.T) {
		f := b5hPrepare(t)
		dec := decodePackagePlain(t, f.bundle)
		// Independently rebuild a valid envelope around an invalid note. The
		// body/metadata canaries remain present; only the required note id is
		// removed. Recompute file size/hash so rejection reaches memory Check,
		// not an unrelated checksum/manifest error.
		path := b5hPrefix + "memories/a.md"
		dec.Payload[path] = bytes.Replace(dec.Payload[path], []byte("id: a\n"), nil, 1)
		f.manifest.Files[path] = omnpkg.FileInfo{SHA256: sha256hex(dec.Payload[path]), Size: int64(len(dec.Payload[path]))}
		for i := range f.manifest.Elements {
			if f.manifest.Elements[i].Type == omnpkg.ElementTypeAgentMemory {
				f.manifest.Elements[i].Bytes -= int64(len("id: a\n"))
			}
		}
		payload := map[string][]byte{}
		for name, raw := range dec.Payload {
			if name != "manifest.json" { // buildPackage writes exactly one manifest itself
				payload[name] = raw
			}
		}
		body := buildPackage(t, f.manifest, payload)
		up, err := omnpkg.StageUpload(context.Background(), bytes.NewReader(body), f.target.dir,
			omnpkg.StageOptions{ContentLength: int64(len(body)), Ledger: omnpkg.NewDiskLedger(f.target.Home())})
		b5hErrorSample(t, f.dir, "upload-refusal", err)
		require.Nil(t, up)
		var pe *omnpkg.PackageError
		require.ErrorAs(t, err, &pe)
		require.Equal(t, "invalid_element", pe.Code)
		require.Equal(t, "agent_memory", pe.Detail["element_type"])
		require.Equal(t, b5hMemoryRef, pe.Detail["element"])
		require.Equal(t, path, pe.Detail["file"])
		f.check("upload-refusal")
	})

	t.Run("scanner_failure_is_value_free_through_real_upload_Check", func(t *testing.T) {
		f := b5hPrepare(t)
		dec := decodePackagePlain(t, f.bundle)
		name := b5hPrefix + "memories/a.md"
		// An oversized front-matter line reaches the quiet parser through Check;
		// the archive stays valid, so no unrelated checksum error can pass this.
		oldSize := len(dec.Payload[name])
		dec.Payload[name] = bytes.Replace(dec.Payload[name], []byte("---\n"),
			[]byte("---\nprivate_line: CANARY_CONF"+strings.Repeat("x", bufio.MaxScanTokenSize+1)+"\n"), 1)
		f.manifest.Files[name] = omnpkg.FileInfo{SHA256: sha256hex(dec.Payload[name]), Size: int64(len(dec.Payload[name]))}
		for i := range f.manifest.Elements {
			if f.manifest.Elements[i].Type == omnpkg.ElementTypeAgentMemory {
				f.manifest.Elements[i].Bytes += int64(len(dec.Payload[name]) - oldSize)
			}
		}
		payload := map[string][]byte{}
		for path, raw := range dec.Payload {
			if path != "manifest.json" {
				payload[path] = raw
			}
		}
		body := buildPackage(t, f.manifest, payload)
		up, err := omnpkg.StageUpload(context.Background(), bytes.NewReader(body), f.target.dir,
			omnpkg.StageOptions{ContentLength: int64(len(body)), Ledger: omnpkg.NewDiskLedger(f.target.Home())})
		require.Nil(t, up)
		var pe *omnpkg.PackageError
		require.ErrorAs(t, err, &pe)
		require.Equal(t, omnpkg.CodeInvalidElement, pe.Code)
		require.Equal(t, b5hMemoryRef, pe.Detail["element"])
		require.Equal(t, name, pe.Detail["file"])
		b5hErrorSample(t, f.dir, "scanner-upload-refusal", err)
		f.check("scanner-upload-refusal")
	})
}

func TestB5HCanaryScannerPositiveControl(t *testing.T) {
	for _, canary := range b5hCanaries {
		raw, err := json.Marshal(map[string]string{"accidental_note_value": canary})
		require.NoError(t, err)
		require.Equal(t, []string{canary}, b5hLeaks(raw), "same scanner used on every real channel detects %s", canary)
	}
	require.Empty(t, b5hLeaks([]byte(`{"name":"Memory","notes":2,"bytes":300}`)))
}

// Keep io in the driver boundary: payload positive controls must consume all
// bytes, so DiskPayloadSource's integrity check cannot be bypassed by Close.
func b5hReadPayload(t *testing.T, p omnpkg.PayloadSource, path string) []byte {
	t.Helper()
	r, err := p.Open(path)
	require.NoError(t, err)
	raw, readErr := io.ReadAll(r)
	closeErr := r.Close()
	require.NoError(t, readErr)
	require.NoError(t, closeErr)
	return raw
}

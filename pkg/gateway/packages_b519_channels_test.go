package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Missing preview rows are nonfatal assertions: still drive Apply so a
// preview implementation gap cannot hide a result/audit/journal leak.
func b519Rows(t *testing.T, channel string, rows *[]gen.PackageItemRow, f *b519Flow, action string) {
	t.Helper()
	if !assert.NotNil(t, rows, "B5-06/13/17: %s has real memory rows, not an empty observation", channel) {
		return
	}
	refs := make([]string, 0, len(f.refs()))
	for _, row := range *rows {
		if row.Kind != "agent_memory" {
			continue
		}
		refs = append(refs, row.Ref)
		owner := strings.TrimPrefix(row.Ref, "agent_memory:")
		assert.Equal(t, &owner, row.Owner, "%s memory owner", channel)
		assert.Equal(t, action, string(row.Action), "%s memory action", channel)
		counts := map[string]int{"notes": 1, "retrospectives": 0, "summaries": 0}
		prefix := "omnipus/memory/workspace/" + f.workspace + "/"
		if owner == "agent:"+b519Writer {
			counts["retrospectives"] = 1
			prefix = "omnipus/memory/agent/" + b519Writer + "/"
		} else {
			counts["summaries"] = 1
		}
		if action != "export" {
			// Fresh targets contain no same-path file: B5-RM-01/02's kept
			// count is zero; B5-06/ruling 127 keeps zero part keys explicit.
			counts["kept_yours"] = 0
		}
		assert.Equal(t, &counts, row.Counts, "%s exact fixture-derived part counts", channel)
		files := 2 // each selected owner has one note and one retro/summary
		assert.Equal(t, &files, row.FileCount, "%s memory file count", channel)
		if action == "export" {
			assert.Equal(t, "Memory", row.Name, "B5-06 review label is not a note title")
			var size int64
			for path, raw := range f.payload {
				if strings.HasPrefix(path, prefix) {
					size += int64(len(raw))
				}
			}
			assert.Equal(t, &size, row.Bytes, "B5-06 byte size comes from the fixture, not observed output")
		}
	}
	sort.Strings(refs)
	assert.Equal(t, f.refs(), refs, "%s observes both real memory owners exactly once", channel)
}

func (f *b519Flow) export(t *testing.T) {
	t.Helper()
	roots := []gen.PackageElementRef{{Type: "workspace", Id: f.workspace}}
	types := []gen.PackageExportPlanRequestTypes{"memory"}
	body := b519JSON(t, gen.PackageExportPlanRequest{
		Scope: "pick", AgentIds: []string{b519Writer}, Roots: &roots, Types: &types,
	})
	got := b519Call(t, f.source, http.MethodPost, "/api/v1/packages/export/plan", body)
	f.response(t, "review-create", got)
	require.Equal(t, http.StatusCreated, got.Code, "B5-19 real review; body=%s", got.Body)
	var review gen.PackageExportPlan
	require.NoError(t, json.Unmarshal(got.Body, &review))
	b519Rows(t, "review", review.Items, f, "export")
	refs, notices := make([]string, 0, len(f.refs())), 0
	for _, d := range review.Disclosures {
		if d.Code == "memory_copied" {
			notices++
			require.NotNil(t, d.Refs, "B5-09 disclosure names memory refs")
			refs = append(refs, (*d.Refs)...)
		}
	}
	sort.Strings(refs)
	require.Equal(t, 1, notices, "B5-09 payload is explicitly disclosed")
	require.Equal(t, f.refs(), refs, "B5-09 both nonempty owners are disclosed")
	path := "/api/v1/packages/export/plan/" + review.PlanId.String()
	read := b519Call(t, f.source, http.MethodGet, path, nil)
	f.response(t, "review-read", read)
	require.Equal(t, http.StatusOK, read.Code)
	require.Equal(t, b2JSON(t, got.Body), b2JSON(t, read.Body), "readback is the very same review")
	download := callPackageDownload(t, f.source, review.PlanId.String())
	require.Equal(t, http.StatusOK, download.Code, "actual disclosed download; body=%s", download.Body)
	f.sample(t, "download-headers.json", b519JSON(t, download.Hdr))
	f.bundle = download.Body // This body is the one allowed, disclosed payload channel.
	b519Put(t, filepath.Join(f.dir, "disclosed.omnpkg"), f.bundle)
	tr := tarNew(t, decompressZstd(t, f.bundle))
	decoded := map[string][]byte{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		raw := readTar(t, tr, hdr)
		require.NotContains(t, decoded, hdr.Name, "archive fixture decoder rejects duplicate entries")
		decoded[hdr.Name] = raw
		f.parts = append(f.parts, tarPart{name: hdr.Name, body: raw})
	}
	require.Contains(t, decoded, "manifest.json", "a real manifest was observed")
	f.sample(t, "manifest-raw.json", decoded["manifest.json"])
	f.manifest = b2JSON(t, decoded["manifest.json"])
	f.sample(t, "manifest-decoded.json", b519JSON(t, f.manifest))
	joined := make([]byte, 0, f.payloadSize())
	for path, want := range f.payload {
		require.Equal(t, want, decoded[path], "DB5-3 negative control: canaries must survive only in disclosed payload %s", path)
		joined = append(joined, decoded[path]...)
	}
	require.Equal(t, b519Canaries[:6], b519Leaks(joined), "DB5-3 payload includes all valid-input canaries, not a redacted/no-op export")
	f.audit(t, f.source, "export", "", "source-export")
	f.logs("download")
}

func (f *b519Flow) audit(t *testing.T, api *restAPI, operation, outcome, label string) {
	t.Helper()
	// Scan the entire actual disk audit, not a test-written entry, filtered
	// details, or the native logger mistaken for the audit logger.
	raw := b519Read(t, filepath.Join(api.homePath, "system", "audit.jsonl"))
	f.sample(t, label+"-audit.jsonl", raw)
	matches := 0
	for i, entry := range readPackageAuditEntries(t, api.homePath) {
		f.sample(t, fmt.Sprintf("%s-entry-%03d.json", label, i), b519JSON(t, entry))
		if entry.Details["operation"] == operation {
			matches++
			// B5-19 requires observing the actual export entry, not an
			// invented export outcome field. Apply outcomes are specified.
			if outcome != "" {
				require.Equal(t, outcome, entry.Details["outcome"], "actual %s audit outcome", operation)
			}
			require.Equal(t, envTokenUser.Username, entry.User, "real authenticated audit actor")
		}
	}
	require.Equal(t, 1, matches, "B5-19 audit scan actually includes the %s operation", operation)
}

func (f *b519Flow) journal(t *testing.T, label, state string) omnpkg.JournalFile {
	t.Helper()
	dir := filepath.Join(f.target.homePath, "backups", ".staging", f.preview.StagingId)
	raw := b519Read(t, b2JournalPath(f.target.homePath, f.preview.StagingId))
	f.sample(t, label+"-journal.json", raw)
	j, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err, "reopen the real gateway journal")
	require.Equal(t, state, string(j.State), "gateway journal %s state", label)
	refs := make([]string, 0, len(f.refs()))
	entries, err := os.ReadDir(filepath.Join(dir, "private"))
	require.NoError(t, err, "real memory receipt metadata exists")
	for _, it := range j.Items {
		if it.Kind != "agent_memory" {
			continue
		}
		refs = append(refs, it.Ref)
		require.NotEmpty(t, it.Receipts, "B5-14 real per-file evidence, not an empty journal item")
		seen := 0
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), it.Receipts+".") {
				seen++
				data := b519Read(t, filepath.Join(dir, "private", entry.Name()))
				f.sample(t, label+"-receipt-"+entry.Name()+".json", data)
			}
		}
		require.GreaterOrEqual(t, seen, 2, "B5-14 one real plan and at least one done chunk for %s", it.Ref)
	}
	sort.Strings(refs)
	require.Equal(t, f.refs(), refs, "gateway journal contains both real memory items")
	return j
}

func (f *b519Flow) imported(t *testing.T, j omnpkg.JournalFile) []string {
	t.Helper()
	require.Len(t, j.AgentIDs, 1, "fixture imports exactly the selected agent")
	id := j.AgentIDs[0]
	require.NotEqual(t, b519Writer, id, "B5-15 source agent id is remapped")
	require.Equal(t, b519Writer, j.AgentSources[id])
	paths := make([]string, 0, len(f.payload))
	joined := make([]byte, 0, f.payloadSize())
	for _, it := range j.Items {
		if it.Kind != "agent_memory" {
			continue
		}
		require.NotEmpty(t, it.OwnerTarget, "real memory targets were allocated")
		ownerType := "workspace"
		sourceID := f.workspace
		ownerFolder := "workspaces"
		if it.Owner == "agent:"+b519Writer {
			ownerType, sourceID, ownerFolder = "agent", b519Writer, "agents"
			require.Equal(t, id, it.OwnerTarget)
		}
		prefix := "omnipus/memory/" + ownerType + "/" + sourceID + "/"
		for path, original := range f.payload {
			if !strings.HasPrefix(path, prefix) {
				continue
			}
			rel, want := strings.TrimPrefix(path, prefix), original
			if strings.HasPrefix(rel, "memories/") {
				want = b519Note(strings.TrimSuffix(filepath.Base(rel), ".md"), id, `""`)
			}
			if strings.HasPrefix(rel, "carry-forward/") {
				rel = "carry-forward/" + id + ".md"
			}
			target := filepath.Join(f.target.homePath, ownerFolder, it.OwnerTarget, ".omnipus", filepath.FromSlash(rel))
			raw := b519Read(t, target)
			require.Equal(t, want, raw, "B5-15/DB5-3: canaries survive real import with only specified identity rewrites: %s", rel)
			paths = append(paths, target)
			joined = append(joined, raw...)
		}
	}
	require.Len(t, paths, 4, "two notes, one retrospective and one summary actually imported")
	require.Equal(t, b519Canaries[:6], b519Leaks(joined), "DB5-3 imported-file positive control")
	return paths
}

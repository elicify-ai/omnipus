package omnpkg_test

// Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md
// lines 596–598 (134) and 701–704 (150 Q-B3): one element, one name on every screen.
// Expected labels come from the same element's real export-plan row, not a
// pasted literal or a production constant read directly by the test. The
// filesystem, registered kind, Write, receipts, and Result all remain real.

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func ruling150ResultLabel(t *testing.T, kind string) {
	t.Helper()
	for _, mode := range []string{omnpkg.ItemActionReplace, omnpkg.ItemActionMerge} {
		t.Run(mode, func(t *testing.T) {
			incoming := map[string]string{"existing.txt": "imported existing", "new.txt": "imported addition"}
			c := oeNew(t, kind, mode,
				map[string]string{"existing.txt": "person's existing", "untouched.txt": "person's other file"}, incoming)

			// Given the same source element on the real export review, plus a
			// second kind to reject the wrong-kind/same-label mutant.
			source := newFakeHost(t)
			require.NoError(t, workspace.SaveRecord(source.Home(), workspace.Workspace{ID: wiSrc, Name: "Label source", Status: "active"}))
			require.NoError(t, os.MkdirAll(filepath.Join(workspace.WorkDir(source.Home(), wiSrc), "kb", ".obsidian"), 0o700))
			wiPut(t, source.Home(), wiSrc, "root.txt", "source work file")
			wiPut(t, source.Home(), wiSrc, "kb/note.md", "source knowledge note")
			for rel, body := range incoming {
				wiPut(t, source.Home(), wiSrc, c.folder+rel, body)
			}
			plan, err := omnpkg.BuildExportPlan(source, newFakeSource(), omnpkg.Selection{
				Scope: omnpkg.ScopeWorkspace, Roots: []omnpkg.ElementRef{{Type: omnpkg.ElementTypeWorkspace, ID: wiSrc}},
				Types: []string{omnpkg.IncludeFiles, omnpkg.IncludeKnowledge}, TypesGiven: true,
			}, time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC))
			require.NoError(t, err)
			require.NotNil(t, plan)
			var same, other []omnpkg.ItemRow
			for _, row := range plan.Items {
				if row.Ref == c.el.Ref {
					same = append(same, row)
				} else if row.Kind == omnpkg.ElementTypeWorkFiles || row.Kind == omnpkg.ElementTypeKnowledge {
					other = append(other, row)
				}
			}
			require.Len(t, same, 1, "ruling 150: the export review contains this exact element once")
			require.Len(t, other, 1, "negative control: another real file-kind export row exists")
			exported := same[0]
			require.Equal(t, kind, exported.Kind)
			require.Equal(t, c.el.SourceID, exported.SourceID)
			require.Equal(t, c.el.Owner, exported.Owner)
			require.Equal(t, omnpkg.RowActionExport, exported.Action)
			require.NotEmpty(t, exported.KindLabel)
			require.NotEmpty(t, other[0].KindLabel)
			require.NotEqual(t, other[0].KindLabel, exported.KindLabel, "the two different kinds have different export labels")

			// When the real kind writes Replace/Merge and reports its result
			// from the persisted receipts, not from a hand-constructed row.
			it, _ := c.plan(t, false)
			disk, _ := oeDirStore(t, filepath.Join(t.TempDir(), "private"))
			c.h.RunCtx.Private = disk
			require.NoError(t, c.kind.Write(context.Background(), c.h, &it, c.payload))
			require.Equal(t, "imported addition", oeRead(t, c.path("new.txt")), "no-op writes cannot pass a label-only test")
			require.Equal(t, "person's other file", oeRead(t, c.path("untouched.txt")))
			wantExisting := "person's existing"
			if mode == omnpkg.ItemActionReplace {
				wantExisting = "imported existing"
			}
			require.Equal(t, wantExisting, oeRead(t, c.path("existing.txt")), "Replace writes; Merge keeps the person's bytes")
			reporter, ok := c.kind.(omnpkg.ResultReporter)
			require.True(t, ok, "ruling 150: registered kind has its real Result reporter")
			row, _, err := reporter.Result(context.Background(), c.h, oeRoundTrip(t, it))
			require.NoError(t, err)
			require.Equal(t, exported.Ref, row.Ref)
			require.Equal(t, exported.Kind, row.Kind)
			require.Equal(t, exported.Owner, row.Owner)
			require.Equal(t, mode, row.Action)
			require.Equal(t, "s1", row.WorkspaceID)
			require.Equal(t, 1, row.Counts["files_added"], "result reports the actual addition")

			// Then the result label is nonempty, never the other kind's label,
			// and exactly the same as the real export review of this element.
			require.NotEmpty(t, row.KindLabel, "ruling 128/134: never an empty element label")
			require.NotEqual(t, other[0].KindLabel, row.KindLabel, "negative control: do not swap the two kind labels")
			require.Equal(t, exported.KindLabel, row.KindLabel, "ruling 150 Q-B3: result KindLabel equals the same element's real export-plan KindLabel")
		})
	}
}

// Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md line 704.
// BDD: Given work files on export review, When Replace/Merge finishes, Then its result carries the same kind label.
func TestRuling150WorkFilesResultKindLabelMatchesExportPlan(t *testing.T) {
	ruling150ResultLabel(t, omnpkg.ElementTypeWorkFiles)
}

// Traces to: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md line 704.
// BDD: Given knowledge on export review, When Replace/Merge finishes, Then its result carries the same kind label.
func TestRuling150KnowledgeResultKindLabelMatchesExportPlan(t *testing.T) {
	ruling150ResultLabel(t, omnpkg.ElementTypeKnowledge)
}

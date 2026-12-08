package gateway

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// A supported extension kind at the ItemKind boundary. Its decisions and
// target writes are simple test inputs; gateway replan/digest/Apply remain real.
type b8DecisionDigestKind struct {
	*b8ProbeKind
	writes []string
}

func (k *b8DecisionDigestKind) Plan(_ context.Context, h omnpkg.Host, els []omnpkg.ManifestElement, _ omnpkg.PayloadSource, _ bool) (omnpkg.KindPlan, error) {
	var plan omnpkg.KindPlan
	for _, el := range els {
		ref := b8ProbeType + ":" + el.SourceID
		action := omnpkg.ItemActionAdd
		if d, ok := h.Run().Decisions[ref]; ok {
			action = d.Action
		}
		plan.Items = append(plan.Items, omnpkg.JournalItem{Ref: ref, Kind: b8ProbeType, Target: el.SourceID, TargetRevision: "revision-before", Action: action, State: omnpkg.ItemStatePlanned, Phase: 10})
		plan.Rows = append(plan.Rows, omnpkg.ItemRow{Ref: ref, Kind: b8ProbeType, Name: el.Name, SourceID: el.SourceID, Action: action, TargetID: el.SourceID, TargetName: el.Name, ProposedName: el.Name})
	}
	return plan, nil
}

func (k *b8DecisionDigestKind) Write(ctx context.Context, h omnpkg.Host, it *omnpkg.JournalItem, p omnpkg.PayloadSource) error {
	k.writes = append(k.writes, it.Ref+"="+it.Action)
	return k.b8ProbeKind.Write(ctx, h, it, p)
}

// Corrected CA175 / D8-5: same package and mode; exactly one row's decision
// changes. An independent literal canonical vector also kills the mutant that
// omits action but happens to retain a changed target field.
func TestB8Replan_ReplaceDecisionBindsApplyDigest(t *testing.T) {
	for _, old := range []bool{false, true} {
		name := "new_digest_applies_replace"
		if old {
			name = "old_digest_refused_before_any_write"
		}
		t.Run(name, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			kind := &b8DecisionDigestKind{b8ProbeKind: newB8ProbeKind()}
			packageT5.Kinds = []omnpkg.ItemKind{kind}
			elements := make([]b8BundleElement, 0, 2)
			for _, id := range []string{"w1", "w2"} {
				b6Write(t, b8ProbePath(f.api.homePath, id), []byte("before"))
				elements = append(elements, b8BundleElement{Element: omnpkg.ManifestElement{Type: b8ProbeType, SourceID: id, Name: id}, Files: map[string][]byte{"omnipus/b8-probe/" + id + ".md": []byte("widget payload\n")}})
			}
			bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Digest Writer"}, elements...)
			b8UploadBundle(t, f, bundle)
			first := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
			require.NotNil(t, first.PlanDigest)
			require.Equal(t, "add", string(b8Row(t, first.Items, b8ProbeType+":w1").Action))
			require.Equal(t, "add", string(b8Row(t, first.Items, b8ProbeType+":w2").Action))
			target := "w1"
			decisions := []gen.PackageImportDecision{{Ref: b8ProbeType + ":w1", Action: "replace", TargetId: &target}}
			second := b8Preview(t, b8Replan(t, f, f.first, "replace", decisions))
			require.NotNil(t, second.PlanDigest)
			require.NotEqual(t, *first.PlanDigest, *second.PlanDigest, "one row's Replace decision invalidates old consent")
			require.Equal(t, "replace", string(b8Row(t, second.Items, b8ProbeType+":w1").Action))
			require.Equal(t, "add", string(b8Row(t, second.Items, b8ProbeType+":w2").Action), "the other row did not change")
			canonical := fmt.Sprintf(`{"package_sha256":"%s","mode":"replace","rows":[["agent:%s","add","","","Digest Writer"],["b8-future-widget:w1","replace","w1","revision-before","w1"],["b8-future-widget:w2","add","","","w2"]]}`, sha256hex(bundle), specSourceID)
			require.Equal(t, sha256hex([]byte(canonical)), *second.PlanDigest, "literal D8-5 vector binds the action itself")
			require.Empty(t, kind.writes, "both previews are read-only")
			before := b2WriteImage(t, f.api.homePath)
			digest := second.PlanDigest
			if old {
				digest = first.PlanDigest
			}
			got := b8Apply(t, f, f.first, "replace", digest, decisions)
			if old {
				requirePackageStatus(t, got, http.StatusConflict, "plan_digest_mismatch")
				require.Empty(t, kind.writes, "old consent is refused before every Write")
				require.Equal(t, before, b2WriteImage(t, f.api.homePath))
				for _, id := range []string{"w1", "w2"} {
					require.Equal(t, "before", string(fileBytes(t, b8ProbePath(f.api.homePath, id))))
				}
			} else {
				require.Equal(t, http.StatusOK, got.Code, "fresh Replace digest must be usable; body=%s", got.Body)
				require.Equal(t, []string{b8ProbeType + ":w1=replace", b8ProbeType + ":w2=add"}, kind.writes)
				for _, id := range []string{"w1", "w2"} {
					require.Equal(t, "imported", string(fileBytes(t, b8ProbePath(f.api.homePath, id))))
				}
				j, err := omnpkg.ReadJournal(f.api.packageStagingBase() + "/" + f.id)
				require.NoError(t, err)
				require.Equal(t, omnpkg.JournalDone, j.State)
				require.Len(t, j.Items, 2)
				require.Equal(t, "replace", j.Items[0].Action)
			}
		})
	}
}

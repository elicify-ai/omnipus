//go:build goolm && stdjson

package agent

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func p12305AutoSkillEntry(t *testing.T) (*epWorld, string) {
	t.Helper()
	w := newEPWorld(t, epRow{granted: true, global: "allow", trust: "ask", trustOpen: true}, epOptions{})
	for range 10 {
		w.provider.WithText("done")
	}
	verified, rev, err := skills.SkillVerified(filepath.Join(w.home, "skills"), w.slug)
	require.NoError(t, err)
	require.False(t, verified)
	require.NotEmpty(t, rev)
	p12305NoSkillTrustRecord(t, w)
	p2305WriteTrustOnApprove(t, w.approver)
	p12305SkillEntryAuto(t, w, true)
	return w, rev
}

func p12305NoSkillTrustRecord(t *testing.T, w *epWorld) {
	t.Helper()
	records, err := skills.TrustApprovalsFor(filepath.Join(w.home, "skills"), w.slug)
	require.NoError(t, err)
	assert.Empty(t, records, "Auto use of a revision must not create a durable personal approval")
}

func p12305SkillEntryAuto(t *testing.T, w *epWorld, auto bool) {
	t.Helper()
	require.NoError(t, w.al.MutateConfig(func(cfg *config.Config) error { cfg.Sandbox.AutoApprove = auto; return nil }))
}

func p12305SkillEntryTrustCard(t *testing.T, w *epWorld, after int, rev string) PolicyApprovalReq {
	t.Helper()
	cards := w.skillCards()
	require.GreaterOrEqual(t, len(cards), after+1)
	cards = cards[after:]
	require.Len(t, cards, 1, "one trust card for the unapproved revision")
	card := cards[0]
	require.NotNil(t, card.Skill)
	assert.Equal(t, w.slug, card.Skill.Key)
	assert.Equal(t, rev, card.Skill.Revision)
	assert.Equal(t, []string{"trust"}, card.Skill.OpenChecks)
	return card
}

func p12305NewSkillRequestText(w *epWorld, from int) string {
	var text strings.Builder
	for _, req := range w.provider.AllRequests()[from:] {
		for _, msg := range req {
			text.WriteString(msg.Content)
			text.WriteByte('\n')
		}
	}
	return text.String()
}

// §1/S-05, #2305 part one §1.2: the typed slash path, not a model calling the
// infrastructure tool. With Auto on an unapproved version shows one card; a
// yes loads it and approves that version; no yes records nothing.
func TestP12305SlashSkillAutoDoesNotRecordVersionApproval(t *testing.T) {
	w, rev := p12305AutoSkillEntry(t)

	// Auto on, unapproved version: one card; no yes loads nothing and records nothing.
	from := len(w.provider.AllRequests())
	w.turn("/"+w.slug+" use the instructions", "p1-slash-on-deny")
	p12305SkillEntryTrustCard(t, w, 0, rev)
	assert.NotContains(t, p12305NewSkillRequestText(w, from), epSentinel,
		"No to the trust card gives the model no instructions")
	p12305NoSkillTrustRecord(t, w)

	// A person's yes approves that version: loaded after the yes and recorded.
	w.approver.approve = true
	from = len(w.provider.AllRequests())
	w.turn("/"+w.slug+" use the instructions", "p1-slash-on-yes")
	p12305SkillEntryTrustCard(t, w, 1, rev)
	assert.Contains(t, p12305NewSkillRequestText(w, from), epSentinel, "the yes loaded the installed instructions")
	records, err := skills.TrustApprovalsFor(filepath.Join(w.home, "skills"), w.slug)
	require.NoError(t, err)
	require.Len(t, records, 1, "the yes approves that version")
	assert.Equal(t, w.slug, records[0].Key)
	assert.Equal(t, rev, records[0].Revision)

	// With Auto off the approved version loads with no new card.
	w.approver.approve = false
	p12305SkillEntryAuto(t, w, false)
	from = len(w.provider.AllRequests())
	w.turn("/"+w.slug+" use the instructions", "p1-slash-off")
	assert.Len(t, w.skillCards(), 2, "the approved version loads with no new card")
	assert.Contains(t, p12305NewSkillRequestText(w, from), epSentinel, "the approved version loads its instructions")
}

// §1/S-05, #2305 part one §1.2: requested_skill on the real launcher; the
// model script only produces text, so a child's own Skill call cannot satisfy
// this test. With Auto on an unapproved version shows one card; a yes loads
// it and approves that version; no yes records nothing.
func TestP12305DelegatedSkillAutoDoesNotRecordVersionApproval(t *testing.T) {
	w, rev := p12305AutoSkillEntry(t)
	d := newEPDelegation(t, w, false)
	launch := func(callID string) (steer.LaunchResult, error) {
		return d.launcher.Launch(d.ctx, steer.LaunchRequest{
			SteeringSessionID: d.root, TargetAgentID: epAgent, Task: "Use the skill.",
			Origin:         steer.Origin{Kind: steer.OriginKindDelegate, CallID: callID},
			RequestedSkill: w.slug,
		})
	}

	// Auto on, unapproved version: one card; no yes loads nothing and records nothing.
	from := len(w.provider.AllRequests())
	if res, err := launch("p1-delegate-on-deny"); err == nil {
		require.NoError(t, d.runChild(res))
	}
	card := p12305SkillEntryTrustCard(t, w, 0, rev)
	assert.Equal(t, d.root, epRootOf(t, w.al, card.SessionID), "trust card belongs to the requesting chat")
	assert.NotContains(t, p12305NewSkillRequestText(w, from), epSentinel,
		"No to the trust card gives the child no instructions")
	p12305NoSkillTrustRecord(t, w)

	// A person's yes approves that version: loaded after the yes and recorded.
	w.approver.approve = true
	from = len(w.provider.AllRequests())
	res, err := launch("p1-delegate-on-yes")
	require.NoError(t, err, "the delegation runs after the person approves")
	require.NoError(t, d.runChild(res))
	p12305SkillEntryTrustCard(t, w, 1, rev)
	require.NotEmpty(t, w.provider.AllRequests()[from:], "instrument: child actually reached its model")
	assert.Contains(t, p12305NewSkillRequestText(w, from), epSentinel, "the child's first request has the installed instructions")
	records, err := skills.TrustApprovalsFor(filepath.Join(w.home, "skills"), w.slug)
	require.NoError(t, err)
	require.Len(t, records, 1, "the yes approves that version")
	assert.Equal(t, w.slug, records[0].Key)
	assert.Equal(t, rev, records[0].Revision)

	// With Auto off the approved version loads with no new card.
	w.approver.approve = false
	p12305SkillEntryAuto(t, w, false)
	from = len(w.provider.AllRequests())
	if res, err := launch("p1-delegate-off"); err == nil {
		require.NoError(t, d.runChild(res))
	}
	assert.Len(t, w.skillCards(), 2, "the approved version loads with no new card")
	assert.Contains(t, p12305NewSkillRequestText(w, from), epSentinel, "the approved version loads its instructions")
}

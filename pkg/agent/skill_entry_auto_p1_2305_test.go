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
	w.provider.WithText("done")
	verified, rev, err := skills.SkillVerified(filepath.Join(w.home, "skills"), w.slug)
	require.NoError(t, err)
	require.False(t, verified)
	require.NotEmpty(t, rev)
	p12305NoSkillTrustRecord(t, w)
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
	require.GreaterOrEqual(t, len(cards), after)
	cards = cards[after:]
	require.Len(t, cards, 1, "only the Auto-off request asks to trust this revision")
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

// §1/S-05: the typed slash path, not a model calling the infrastructure tool.
func TestP12305SlashSkillAutoDoesNotRecordVersionApproval(t *testing.T) {
	w, rev := p12305AutoSkillEntry(t)
	w.turn("/"+w.slug+" use the instructions", "p1-slash-on")
	assert.Empty(t, w.skillCards(), "Auto slash use must not ask about this unapproved revision")
	assert.Contains(t, w.allRequestText(), epSentinel, "this real slash turn loaded the installed instructions")
	p12305NoSkillTrustRecord(t, w)
	cards, requests := len(w.skillCards()), len(w.provider.AllRequests())
	p12305SkillEntryAuto(t, w, false)
	// Use the same stored skill and version, but a fresh chat so a repeat of
	// the earlier chat's prompt cannot masquerade as another skill injection.
	w.turn("/"+w.slug+" use the instructions", "p1-slash-off")
	p12305SkillEntryTrustCard(t, w, cards, rev)
	assert.NotContains(t, p12305NewSkillRequestText(w, requests), epSentinel, "No to the trust card gives the model no instructions")
	p12305NoSkillTrustRecord(t, w)
}

// §1/S-05: requested_skill on the real launcher; the model script only
// produces text, so a child's own Skill call cannot satisfy this test.
func TestP12305DelegatedSkillAutoDoesNotRecordVersionApproval(t *testing.T) {
	w, rev := p12305AutoSkillEntry(t)
	d := newEPDelegation(t, w, false)
	res, err := d.launch(w.slug)
	if assert.NoError(t, err, "Auto must make this delegation usable without a trust decision") {
		require.NoError(t, d.runChild(res))
		require.NotEmpty(t, w.provider.AllRequests(), "instrument: child actually reached its model")
		assert.Contains(t, w.requestText(0), epSentinel, "the child's first request has the installed instructions")
	}
	assert.Empty(t, w.skillCards(), "Auto delegation must not ask about this unapproved revision")
	p12305NoSkillTrustRecord(t, w)
	cards, requests := len(w.skillCards()), len(w.provider.AllRequests())
	p12305SkillEntryAuto(t, w, false)
	res, err = d.launcher.Launch(d.ctx, steer.LaunchRequest{
		SteeringSessionID: d.root, TargetAgentID: epAgent, Task: "Use the skill.",
		Origin:         steer.Origin{Kind: steer.OriginKindDelegate, CallID: "p1-skill-delegate-auto-off"},
		RequestedSkill: w.slug,
	})
	if err == nil {
		require.NoError(t, d.runChild(res))
	} // The oracle is the card and absence of instructions, not a chosen refusal text.
	card := p12305SkillEntryTrustCard(t, w, cards, rev)
	assert.Equal(t, d.root, epRootOf(t, w.al, card.SessionID), "trust card belongs to the requesting chat")
	assert.NotContains(t, p12305NewSkillRequestText(w, requests), epSentinel, "No to the trust card must not preload instructions")
	p12305NoSkillTrustRecord(t, w)
}

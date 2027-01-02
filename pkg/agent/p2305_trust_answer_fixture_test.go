//go:build goolm && stdjson

package agent

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/require"
)

// p2305WriteTrustOnApprove makes approver do what the gateway's card-answer
// handler does when a person answers a skill trust card with yes: record the
// approval of that skill revision (S-05: after the yes the version is
// approved, and loading it again shows no card). The production write lives in
// pkg/gateway's answerSkillCard; agent-level fixtures need the same effect on
// the answering side of the approver boundary so a yes behaves as in the app.
func p2305WriteTrustOnApprove(t *testing.T, approver *autoRecordingApprover) {
	t.Helper()
	root := filepath.Join(omnipusHome(), "skills")
	approver.onRequest = func(req PolicyApprovalReq) {
		if !approver.approve || req.Skill == nil || !slices.Contains(req.Skill.OpenChecks, "trust") {
			return
		}
		require.NoError(t, skills.RecordTrustApproval(root, skills.TrustApproval{
			Key:        req.Skill.Key,
			Revision:   req.Skill.Revision,
			ApprovedBy: "fixture-person",
			ApprovedAt: time.Now().UTC(),
		}))
	}
}

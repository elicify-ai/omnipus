package agent

// tool_result_cut_text.go: the size limit for results whose tool cuts a long
// text itself (tools.CutText). The tool learns the limits before it runs, so
// that the result fits and can name the position to go on from. A cut here would
// take out the middle.

import (
	"math"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// cutTextExtra is the room, in characters, for what is added to a result after
// its tool: notes, a warning about repeated calls, the frame around text from
// outside.
const cutTextExtra = 2_000

// budgetCap is the part of effectiveCap that comes from the budget alone: one
// result takes at most half of it, and those of one message fit in it together.
// 0 means that there is no budget.
func (p resultCapPolicy) budgetCap(parallelN int) int {
	if p.Budget <= 0 {
		return 0
	}
	limit := int(math.Floor(0.5 * float64(p.Budget) * estimatorCharsPerToken))
	if parallelN > 1 && parallelN*limit*2/5 > p.Budget {
		limit /= parallelN
	}
	return max(limit, 1)
}

// capFor is effectiveCap, except for text that its tool has cut. There the
// configured limit counts the text and not what stands around it. The limit from
// the budget counts everything, as always.
func (p resultCapPolicy) capFor(surface toolResultSurface, parallelN int, cut *tools.CutText) int {
	if cut == nil || surface != surfaceBuiltinSuccess {
		return p.effectiveCap(surface, parallelN)
	}
	limit := p.BuiltinSuccessCap + max(cut.Around, 0) + cutTextExtra
	if budget := p.budgetCap(parallelN); budget > 0 {
		limit = min(limit, budget)
	}
	return limit
}

// textLimits is what a tool that cuts its text itself has to keep to, so that
// capFor lets the result through.
func (p resultCapPolicy) textLimits(parallelN int) tools.TextLimits {
	limits := tools.TextLimits{Text: p.BuiltinSuccessCap}
	if budget := p.budgetCap(parallelN); budget > 0 {
		limits.Message = max(budget-cutTextExtra, budget/2, 1)
	}
	return limits
}

// textLimitsFor returns the limits for the result of a call that ts is about to
// make. parallelN is the number of calls in the same message.
func (al *AgentLoop) textLimitsFor(ts *turnState, parallelN int) tools.TextLimits {
	var settings config.ContextSettings
	if cfg := al.GetConfig(); cfg != nil {
		settings = cfg.Context
	}
	return capPolicyFor(settings, turnBudget(ts)).textLimits(max(1, parallelN))
}

// turnBudget is the budget that a result in this turn is measured against, 0
// without an agent.
func turnBudget(ts *turnState) int {
	if ts == nil || ts.agent == nil {
		return 0
	}
	return agentContextBudget(ts.agent)
}

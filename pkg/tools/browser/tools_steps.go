package browser

// tools_steps.go — browser_steps: several browser tools in one call.
//
// This file reads the list, runs it in order and writes the result. How a step
// is run is the engine's business (StepRunner): a step takes the same way as that
// tool called on its own, so there is no second way that could be easier.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// StepsToolName is the name of the tool that runs several browser tools.
const StepsToolName = "browser_steps"

const (
	maxSteps = 25
	// stepsTimeLimit bounds one call with all its steps. Each step also keeps the
	// limit of its own tool.
	stepsTimeLimit = 3 * time.Minute
	// middleResultChars bounds the result of every step but the last one run.
	middleResultChars = 2000
)

// CanBeStep reports whether browser_steps may run the tool. Not itself, and not
// the two tools that need a person.
func CanBeStep(tool string) bool {
	switch tool {
	case StepsToolName, "browser_login", "browser_handover":
		return false
	}
	return slices.ContainsFunc(BrowserBuiltinMetadata(), func(t tools.Tool) bool { return t.Name() == tool })
}

// StepRunner runs a tool as a step of the current call, the way the engine runs a
// call of its own. The engine puts it on the call's context.
type StepRunner interface {
	// CheckStep looks at a step without running it: may the agent use the tool
	// without a question, and if so, would the call be refused for another reason?
	// refusal is that call's own refusal, or empty.
	CheckStep(tool string, args map[string]any) (permission ToolPermission, refusal string)
	// RunStep runs the step. It is cancelled when limit ends.
	RunStep(limit context.Context, tool string, args map[string]any) StepResult
	// PersonWrote reports whether a person's message is waiting for this turn.
	PersonWrote() bool
}

// StepResult is what became of one step.
type StepResult struct {
	// Result is the tool's result, or the refusal if the step was not run.
	Result *tools.ToolResult
	// Text is the result as the agent reads it. The tool's text is cut to limit
	// characters; 0 means whole.
	Text func(limit int) string
	// Held: nothing was done because a person or another agent has the tab.
	Held bool
	// TurnOver: the turn has ended, for example with Stop. Nobody reads a result.
	TurnOver bool
	// Stopped: the turn is ending, so the step was not started.
	Stopped bool
	// StoppedByTurn: an accepted Stop, not a generic cancellation, prevented the step.
	StoppedByTurn bool
}

type stepRunnerKey struct{}

// WithStepRunner lets browser_steps run steps in this call.
func WithStepRunner(ctx context.Context, r StepRunner) context.Context {
	return context.WithValue(ctx, stepRunnerKey{}, r)
}

// StepsTool runs several browser tools in one call.
type StepsTool struct {
	tools.BaseTool
	browserAudit
	res ManagerResolver
}

func (t *StepsTool) Name() string                 { return StepsToolName }
func (t *StepsTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *StepsTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *StepsTool) Description() string {
	return "Run up to 25 browser steps in order in one call and stop at the first failure. Each step " +
		"names a browser tool with its arguments; every step runs exactly like that tool called " +
		"on its own — hooks, permission, wheel, address check, audit — so a step never gains a " +
		"right its tool does not have. Permissions are checked before the first step: one step " +
		"that is denied, or would need a person's yes that nothing settles, refuses the whole " +
		"call, naming the step — nothing was done. Checked again right before each step; the run " +
		"stops there without a question, and the steps done are listed. " +
		"No browser_steps, browser_login, browser_handover or ask_person. The result lists every step as done, " +
		"failed, not finished, or not run; middle results are cut to 2,000 characters, the last is complete. At " +
		"most 3 minutes in all. A person taking the wheel ends the run, and the result says which " +
		"steps were done."
}

func (t *StepsTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"steps": map[string]any{
				"type":        "array",
				"maxItems":    maxSteps,
				"description": "Up to 25 steps, in order.",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"tool": map[string]any{
							"type":        "string",
							"description": "A browser tool's exact name.",
						},
						"arguments": map[string]any{
							"type":                 "object",
							"additionalProperties": true,
							"description":          "That tool's arguments.",
						},
					},
				},
			},
		},
		"required": []string{"steps"},
	}
}

// browserStep is one entry of the list and what became of it.
type browserStep struct {
	tool string
	args map[string]any
	// result is nil while the step has not run.
	result *StepResult
}

func (t *StepsTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	runner, ok := ctx.Value(stepRunnerKey{}).(StepRunner)
	if !ok {
		return tools.ErrorResult(StepsToolName + ": steps can only run in an agent's turn. Nothing was done.")
	}
	steps, refusal := readSteps(args)
	if refusal != "" {
		return tools.ErrorResult(StepsToolName + ": " + refusal)
	}
	for i, step := range steps {
		if refusal := checkStep(runner, i+1, step); refusal != "" {
			return tools.ErrorResult(StepsToolName + ": " + refusal)
		}
	}
	scope, failure := resolveTurnScope(ctx, t.res, &t.browserAudit, StepsToolName)
	if failure != nil {
		return failure
	}
	return runSteps(ctx, runner, scope, steps)
}

// readSteps reads the list, or says why it can't be run.
func readSteps(args map[string]any) (steps []*browserStep, refusal string) {
	list, ok := args["steps"].([]any)
	if !ok {
		return nil, "steps must be a list. Nothing was done."
	}
	if len(list) == 0 {
		return nil, "no steps were given. Nothing was done."
	}
	if len(list) > maxSteps {
		return nil, fmt.Sprintf("%d steps were given, at most %d are possible. Nothing was done.", len(list), maxSteps)
	}
	steps = make([]*browserStep, len(list))
	for i, item := range list {
		entry, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Sprintf("step %d must be an object with tool and arguments. No step was run.", i+1)
		}
		step := &browserStep{args: map[string]any{}}
		if step.tool, ok = entry["tool"].(string); !ok {
			return nil, fmt.Sprintf("step %d has no tool. No step was run.", i+1)
		}
		if given, exists := entry["arguments"]; exists && given != nil {
			if step.args, ok = given.(map[string]any); !ok {
				return nil, fmt.Sprintf("step %d (%s): arguments must be an object. No step was run.", i+1, step.tool)
			}
		}
		steps[i] = step
	}
	return steps, ""
}

// halfDone reports whether the step ended without an error before it was finished.
func (s *browserStep) halfDone() bool {
	return s.result != nil && errors.Is(s.result.Result.Err, errHalfDone)
}

// checkStep says why the whole call is refused for a step that could not run now,
// or nothing. A step that waits for a person would outlast the run's time limit.
func checkStep(runner StepRunner, number int, step *browserStep) string {
	if !CanBeStep(step.tool) || step.args["ask_person"] != nil {
		return stepRefused(number, step.tool, "can't be a step")
	}
	permission, refusal := runner.CheckStep(step.tool, step.args)
	switch {
	case refusal != "":
		return fmt.Sprintf("step %d (%s): %s\nNo step was run.", number, step.tool, refusal)
	case permission == ToolForbidden:
		return stepRefused(number, step.tool, "is not allowed")
	case permission == ToolNeedsApproval:
		return stepRefused(number, step.tool, "needs a person's approval")
	}
	return ""
}

func stepRefused(number int, tool, reason string) string {
	return fmt.Sprintf("step %d (%s) %s. No step was run. Call it on its own.", number, tool, reason)
}

// runSteps runs until a step fails or is held, a person takes the wheel or
// writes, or the time is used up.
func runSteps(ctx context.Context, runner StepRunner, scope turnScope, steps []*browserStep) *tools.ToolResult {
	// If a person drives from the start, the steps are refused as usual, or
	// they work in a tab of the agent's own.
	driving := func() bool {
		return personTookWheel(ctx, scope.mgr, scope.key, scope.mgr.focusedTabSet(scope.home))
	}
	wasDriving := driving()
	limit, cancel := context.WithTimeout(ctx, stepsTimeLimit)
	defer cancel()

	for i, step := range steps {
		if runner.PersonWrote() {
			return stepsResult(steps, "The person has written; read the message first.", false)
		}
		result := runner.RunStep(limit, step.tool, step.args)
		if result.TurnOver {
			return tools.ErrorResult(StepsToolName + ": the turn has ended.")
		}
		if result.Stopped {
			out := stepsResult(steps, "The turn was stopped.", false)
			out.DisplayCancelled = result.StoppedByTurn
			return out
		}
		step.result = &result
		isDriving := driving()
		taken := result.Held || isDriving && !wasDriving
		wasDriving = isDriving
		timeUp := errors.Is(limit.Err(), context.DeadlineExceeded) && ctx.Err() == nil
		last := i == len(steps)-1

		switch {
		case result.Result.IsError && timeUp:
			return stepsResult(steps, "The 3 minutes for one call were used up.", true)
		case result.Result.IsError && taken:
			return stepsResult(steps, "A person took the browser.", true)
		case result.Result.IsError:
			return stepsResult(steps, fmt.Sprintf("The run stopped at step %d.", i+1), true)
		case result.Held:
			return heldStepsResult(steps, step, i == 0)
		case last && !step.halfDone():
			return stepsResult(steps, "", false)
		case taken:
			return stepsResult(steps, "A person took the browser.", false)
		case step.halfDone(), errors.Is(result.Result.Err, errTabNotSeen):
			return stepsResult(steps, fmt.Sprintf("The run stopped at step %d.", i+1), false)
		case timeUp:
			return stepsResult(steps, "The 3 minutes for one call were used up.", true)
		case ctx.Err() != nil:
			return stepsResult(steps, "The turn was stopped.", true)
		}
	}
	return stepsResult(steps, "", false)
}

// heldStepsResult stops the group without counting the inner deferral again.
func heldStepsResult(steps []*browserStep, held *browserStep, first bool) *tools.ToolResult {
	why := "A person is driving the browser."
	if d := held.result.Result.Deferred; d != nil && d.Gate == browserWriteLeaseDeferralGate {
		why = "An agent is already using the tab."
	}
	out := stepsResult(steps, why, false)
	out.DisplayCancelled = first
	return out
}

// stepsResult lists every step. why says what ended the run early.
func stepsResult(steps []*browserStep, why string, failed bool) *tools.ToolResult {
	out := &tools.ToolResult{IsError: failed, Silent: !failed}
	done, lastRun := 0, 0
	for i, step := range steps {
		if step.result == nil {
			continue
		}
		lastRun = i
		if !step.result.Result.IsError && !step.result.Held && !step.halfDone() {
			done++
		}
	}
	var text strings.Builder
	fmt.Fprintf(&text, "%s: %d of %d steps are done.", StepsToolName, done, len(steps))
	if why != "" {
		text.WriteString(" " + why)
	}
	for i, step := range steps {
		fmt.Fprintf(&text, "\n%d. %s: ", i+1, step.tool)
		if step.result == nil {
			text.WriteString("not run")
			continue
		}
		limit := middleResultChars
		if i == lastRun {
			limit = 0
		}
		result := step.result.Result
		switch {
		case step.result.Held:
			text.WriteString("not run\n")
		case result.IsError:
			text.WriteString("failed\n")
		case step.halfDone():
			text.WriteString("not finished\n")
		default:
			text.WriteString("done\n")
		}
		text.WriteString(step.result.Text(limit))
		if i == lastRun {
			out.Hint = result.Hint // it belongs to the page as it is now
		}
		out.Media = append(out.Media, result.Media...)
		out.InspectionImages = append(out.InspectionImages, result.InspectionImages...)
		out.InspectionPDFs = append(out.InspectionPDFs, result.InspectionPDFs...)
	}
	out.ForLLM = text.String()
	return out
}

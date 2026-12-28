package agent

// Notifications spec §13.2 and §13.7: the per-code lines that name a fact
// beyond the provider's words — the agent, the tool, the working folder, the
// Judge's time limit, the models of a switch. Each line is a catalogue
// variant filled from facts known where the error arose. A fact that is not
// known there is never invented: the line without it (the plain catalogue
// message) is used instead. {path} and {reason} are masked.

import (
	"errors"
	"io/fs"
	"strconv"
	"strings"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// Catalogue variant keys of the fact lines (contracts LLMError
// x-user-messages).
const (
	factVariantAgent    = "agent"
	factVariantProvider = "provider"
	factVariantTool     = "tool"
	factVariantPath     = "path"
	factVariantSeconds  = "seconds"
	factVariantSwitched = "switched"
	factVariantNotSent  = "not_sent"
	factVariantNotSetUp = "not_configured"
)

// factReasonMax bounds a {reason} or {path} value in a line.
const factReasonMax = 200

// factsError carries emit-site facts on an error so the one assembly in
// TranslateTurnError can name them. It changes neither the message nor the
// identity of the error it wraps.
type factsError struct {
	err      error
	agent    string
	provider string
	model    string
}

func (e *factsError) Error() string { return e.err.Error() }
func (e *factsError) Unwrap() error { return e.err }

// withErrorFacts attaches the agent's display name and the provider and
// model in effect to err; empty values stay unknown.
func withErrorFacts(err error, agent, provider, model string) error {
	if err == nil {
		return nil
	}
	return &factsError{err: err, agent: agent, provider: provider, model: model}
}

// withAgentNameFact attaches the agent's display name to a refusal that
// does not name it yet; other errors pass through unchanged.
func withAgentNameFact(err error, agent string) error {
	if err == nil || agent == "" || !errors.Is(err, ErrAgentNotWorkspaceMember) {
		return err
	}
	var f *factsError
	if errors.As(err, &f) && f != nil && f.agent != "" {
		return err
	}
	return withErrorFacts(err, agent, "", "")
}

// judgeTimeLimitError is the cause of an expired Judge deadline: it is
// ErrJudgeTimeLimit, and it remembers the limit in effect.
type judgeTimeLimitError struct {
	seconds int
}

func (e *judgeTimeLimitError) Error() string { return ErrJudgeTimeLimit.Error() }
func (e *judgeTimeLimitError) Unwrap() error { return ErrJudgeTimeLimit }

// newJudgeTimeLimitCause is the context cause for a Judge deadline of d
// seconds (rounded down, at least 1).
func newJudgeTimeLimitCause(seconds int) error {
	if seconds < 1 {
		seconds = 1
	}
	return &judgeTimeLimitError{seconds: seconds}
}

// fillFactVariant renders code's variant key with slots. It is "" when the
// variant does not exist or any slot it names has no value, or a value would
// break the catalogue proof (a brace).
func fillFactVariant(code LLMErrorCode, key string, slots map[string]string) string {
	tmpl := generated.LLMErrorMessageVariants[string(code)][key]
	if tmpl == "" {
		return ""
	}
	pairs := make([]string, 0, 2*len(slots))
	for name, value := range slots {
		if !strings.Contains(tmpl, name) {
			continue
		}
		if value == "" || strings.ContainsAny(value, "{}") {
			return ""
		}
		pairs = append(pairs, name, value)
	}
	out := strings.NewReplacer(pairs...).Replace(tmpl)
	if messageHasSlots(out) {
		return ""
	}
	return out
}

// maskedFact is err's text as a line value: one line, masked, without a
// closing period, bounded; "" when masking fails or nothing is left.
func maskedFact(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	masked, ok := logger.MaskSecretText(text)
	if !ok {
		return ""
	}
	masked = strings.TrimRight(strings.TrimSpace(masked), ".")
	if r := []rune(masked); len(r) > factReasonMax {
		masked = string(r[:factReasonMax]) + "…"
	}
	return masked
}

// innermostError is the deepest single-wrapped error of err's chain.
func innermostError(err error) error {
	for {
		next := errors.Unwrap(err)
		if next == nil {
			return err
		}
		err = next
	}
}

// applyErrorFacts fills llm's line from the facts err carries, for the
// codes whose catalogue line names them. Lines it fills are assembled.
func applyErrorFacts(llm *LLMError, err error) {
	if llm == nil || err == nil {
		return
	}
	var facts factsError
	var fp *factsError
	if errors.As(err, &fp) && fp != nil {
		facts = *fp
	}
	sentence := ""
	switch llm.Code {
	case CodeAgentNotConfigured, CodeModelUnassigned:
		sentence = fillFactVariant(llm.Code, factVariantAgent, map[string]string{
			"{agent}": scrubSlotLabel(facts.agent),
		})
	case CodeNeedsProvider:
		switch {
		case errors.Is(err, providers.ErrProviderNeedsSignIn):
			// The expired sign-in names the provider of the failed call.
			provider := facts.provider
			if provider == "" {
				provider, _, _ = attemptIdentity(err)
			}
			if provider != "" {
				sentence = fillFactVariant(llm.Code, factVariantProvider, map[string]string{
					"{provider}": scrubSlotLabel(providers.DisplayName(provider)),
				})
			}
		case errors.Is(err, ErrAgentNeedsProvider) && facts.provider != "":
			// The provider is not set up: named in the operator's own
			// spelling, never a canonical alternative (SC-010).
			sentence = fillFactVariant(llm.Code, factVariantNotSetUp, map[string]string{
				"{provider}": scrubSlotLabel(facts.provider),
			})
		}
	case CodeContextWindowUnknown:
		if facts.provider != "" {
			sentence = fillFactVariant(llm.Code, factVariantProvider, map[string]string{
				"{provider}": scrubSlotLabel(providers.DisplayName(facts.provider)),
				"{model}":    scrubSlotLabel(facts.model),
			})
		}
	case CodeToolArgs, CodeToolCallTruncated:
		var tae *common.ToolArgumentsError
		if errors.As(err, &tae) && tae != nil {
			model := facts.model
			if model == "" {
				_, model, _ = attemptIdentity(err)
			}
			reason := ""
			if tae.Cause != nil {
				reason = maskedFact(innermostError(tae.Cause).Error())
			}
			sentence = fillFactVariant(llm.Code, factVariantTool, map[string]string{
				"{model}":  scrubSlotLabel(model),
				"{tool}":   scrubSlotLabel(tae.ToolName),
				"{reason}": reason,
			})
		}
	case CodeWorkspaceUnavailable:
		var pe *fs.PathError
		if errors.As(err, &pe) && pe != nil {
			sentence = fillFactVariant(llm.Code, factVariantPath, map[string]string{
				"{path}":   maskedFact(pe.Path),
				"{reason}": maskedFact(pe.Err.Error()),
			})
		}
	case CodeJudgeTimeLimit:
		var jt *judgeTimeLimitError
		if errors.As(err, &jt) && jt != nil {
			sentence = fillFactVariant(llm.Code, factVariantSeconds, map[string]string{
				"{seconds}": strconv.Itoa(jt.seconds),
			})
		}
	case CodeTurnTimedOut:
		// Provider calls only: an external program's timeout carries no
		// provider here and keeps its own line.
		provider := facts.provider
		if provider == "" {
			provider, _, _ = attemptIdentity(err)
		}
		if provider != "" {
			sentence = fillFactVariant(llm.Code, factVariantProvider, map[string]string{
				"{provider}": scrubSlotLabel(providers.DisplayName(provider)),
			})
		}
	}
	if sentence != "" {
		llm.Message = sentence
		llm.ProviderMessage = true
	}
}

// modelSwitchedMessage is the model_unavailable line when the requested
// model could not be used and the reply continued on another one; the plain
// catalogue line when either model is unknown.
func modelSwitchedMessage(requested, used string) string {
	if s := fillFactVariant(CodeModelUnavailable, factVariantSwitched, map[string]string{
		"{model_requested}": scrubSlotLabel(requested),
		"{model_used}":      scrubSlotLabel(used),
	}); s != "" {
		return s
	}
	return defaultUserMessage(CodeModelUnavailable)
}

// modelNotSentMessage is the model_unavailable line when an explicit
// provider and model pair was refused and no reply was made; the plain
// catalogue line when either is unknown.
func modelNotSentMessage(provider, model string) string {
	if provider == "" {
		return defaultUserMessage(CodeModelUnavailable)
	}
	if s := fillFactVariant(CodeModelUnavailable, factVariantNotSent, map[string]string{
		"{provider}": scrubSlotLabel(providers.DisplayName(provider)),
		"{model}":    scrubSlotLabel(model),
	}); s != "" {
		return s
	}
	return defaultUserMessage(CodeModelUnavailable)
}

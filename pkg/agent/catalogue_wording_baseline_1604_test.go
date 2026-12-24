package agent

// Notifications spec §13.2 (the approved wording baseline with the N2 lines,
// D64) and VS-2 (no status code on a main line). The sentences below are
// copied from the approved wording file
// docs/internal/specs/notifications-and-chat-system-messages-wording-2026-10-22.md
// (section 1) with the later changes in §13.2 and VS-1: the N2 table replaces
// the network split and the stalled sentence, `schema` ends with the one
// allowed "please" sentence, `bad_model` says "Pick a new model". Test plan
// T-14.
//
// Each sentence must be one of the code's catalogue sentences, whichever
// variant key holds it. The wording of the no-facts forms is not fixed by the
// baseline and is not asserted here.

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// wordingBaseline lists, per code, sentences the catalogue must hold.
var wordingBaseline = map[string][]string{
	"media_unsupported":    {`{model} can't read this attachment. {provider} said: "{provider_says}". Send the file in another format, or switch to a model that reads it.`},
	"provider_rejected":    {`{model} declined to answer: "{provider_says}". Rephrase the request, or switch model.`},
	"request_too_large":    {`The request was too large for {model}. {provider} said: "{provider_says}". Shorten the message or attachments, or switch to a model with a larger limit.`},
	"provider_auth_failed": {`{provider} rejected the API key: "{provider_says}". Update the key in Settings → Providers.`},
	"rate_limited":         {`{provider} is limiting requests: "{provider_says}". Retry in a moment, or switch model.`},
	"quota_billing":        {`{provider} says your account is out of credit: "{provider_says}". Top up your {provider} account, or switch to another provider.`},
	"network": {
		`I can't reach {provider}: {reason}.`,
		`I can't get a reply from {provider} yet.`,
		`I couldn't reach {provider} ({host}): {reason}. Fix: {fix}`,
	},
	"provider_error": {
		`{provider} answered with an error: "{provider_says}".`,
		`{provider} answered with an error.`,
		`I can't get a reply from {provider} yet.`,
		`{provider} ({host}) answered with an error: "{provider_says}". Fix: {fix}`,
		`{provider} ({host}) answered with an error. Fix: {fix}`,
	},
	"provider_stalled": {
		`{provider} ({host}) stopped sending data for {minutes} min, so I ended the call. Fix: {fix}`,
		`{provider} stopped sending data for {minutes} min, so I ended the call. Fix: {fix}`,
	},
	"content_policy":      {`{provider} blocked this request under its content policy: "{provider_says}". Rephrase the request.`},
	"context_too_long":    {`This conversation is too long for {model}, even after I trimmed older turns. {provider} said: "{provider_says}". Start a new chat, shorten the message, or switch to a model with a larger context.`},
	"tool_args":           {`{model} sent invalid input to the tool {tool}: {reason}. Retry — if it repeats, try another model.`},
	"tool_call_truncated": {`{model} ran out of output space while writing a call to {tool}, so the call was cut off. Ask for the work in smaller steps.`},
	"schema":              {`I sent {provider} a request it could not process — a bug on my side, not your input. {provider} said: "{provider_says}". Retry; if it repeats, please report it to the Omnipus.ai team.`},
	"agent_not_configured": {
		`{agent} isn't on any workspace team yet, so it has nowhere to work. Add it to a workspace team.`,
	},
	"workspace_unavailable": {
		`I couldn't open my working folder ({path}): {reason}. Check disk space and folder permissions.`,
		`{agent}'s working folder ({path}) could not be opened: {reason}.`,
	},
	"model_unavailable": {`{model_requested} isn't available right now, so this reply used {model_used}. Check the model in the agent's settings.`},
	"model_retired":     {`{provider} no longer offers {model}: "{provider_says}". Pick a new model in the agent's settings.`},
	"needs_provider":    {`Your sign-in to {provider} expired. Sign in again under Settings → Providers.`},
	"model_unassigned":  {`{agent} has no model. Pick one in the agent's settings.`},
	"turn_canceled":     {`You stopped this reply.`, `This reply stopped because I was shut down.`},
	"turn_timed_out":    {`{provider} didn't answer within {seconds} s, so I ended the call. Retry; if it repeats, try another model.`},
	"judge_time_limit":  {`The Judge ran out of time ({seconds} s) before it finished checking this work. Raise the Judge time limit in Settings, then check again.`},
	"judge_conclusion_failed": {
		`I couldn't save the Judge's conclusion: {reason}. Reload the chat; if it repeats, check disk space.`,
	},
	"delegated_task_limit":      {`The delegated task "{task}" stopped at its {limit_name} limit ({value}). Open the task to raise the limit or continue.`},
	"context_window_unknown":    {`{provider} didn't report how much context {model} can hold. Set it under Settings → Models → Context length.`},
	"bad_model":                 {`{provider} doesn't offer the model {model}: "{provider_says}". Pick a new model in the agent's settings.`},
	"provider_request_rejected": {`{provider} rejected the request for {model}: "{provider_says}". Retry; if it repeats, please report it to the Omnipus.ai team.`},
	"model_route_unavailable":   {`I couldn't connect to {provider} with its saved settings, so nothing was sent: {reason}. Check the API key and address in Settings → Providers.`},
	"unknown":                   {`This reply failed with an error. {provider} said: "{provider_says}". Retry, or switch model if it repeats.`},
}

// wordingFixes is the closed list of {fix} values (§13.2).
var wordingFixes = []string{
	"check your network or the provider's address in Settings → Providers.",
	"check your proxy or certificate settings.",
	"check your network or proxy.",
	"retry in a moment; if it repeats, switch model.",
	"retry; if it happens again, switch model.",
}

var wordingQuotes = strings.NewReplacer("’", "'", "‘", "'", "“", `"`, "”", `"`)

// catalogueSentencesByCode reads every sentence of the generator's input
// (contracts/asyncapi.yaml, components.schemas.LLMError.x-user-messages),
// whatever key holds it. Typographic quotes are read as plain ones.
func catalogueSentencesByCode(t *testing.T) map[string][]string {
	t.Helper()
	raw, err := os.ReadFile("../../contracts/asyncapi.yaml")
	require.NoError(t, err)
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Messages map[string]map[string]any `yaml:"x-user-messages"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))

	out := map[string][]string{}
	for code, entry := range doc.Components.Schemas["LLMError"].Messages {
		var walk func(key string, value any)
		walk = func(key string, value any) {
			switch typed := value.(type) {
			case string:
				if key != "attribution" {
					out[code] = append(out[code], wordingQuotes.Replace(typed))
				}
			case map[string]any:
				for k, v := range typed {
					walk(k, v)
				}
			}
		}
		walk("", entry)
	}
	return out
}

func TestCatalogueMatchesWordingBaseline(t *testing.T) {
	sentences := catalogueSentencesByCode(t)
	// Instrument check: the catalogue was found and read.
	require.GreaterOrEqual(t, len(sentences), len(wordingBaseline)-1, "the catalogue was not read")
	require.NotEmpty(t, sentences["provider_auth_failed"])

	for code, wanted := range wordingBaseline {
		t.Run(code, func(t *testing.T) {
			for _, sentence := range wanted {
				assert.Contains(t, sentences[code], sentence, "%s: approved sentence missing", code)
			}
		})
	}

	t.Run("no status code on a main line (VS-2)", func(t *testing.T) {
		status := regexp.MustCompile(`\{status\}|\bHTTP [0-9]{3}\b`)
		for code, held := range sentences {
			for _, sentence := range held {
				assert.False(t, status.MatchString(sentence), "%s carries a status code: %s", code, sentence)
			}
		}
	})

	t.Run("a written Fix is the slot or one of the listed sentences", func(t *testing.T) {
		for code, held := range sentences {
			for _, sentence := range held {
				_, fix, found := strings.Cut(sentence, "Fix: ")
				if !found {
					continue
				}
				assert.True(t, fix == "{fix}" || slices.Contains(wordingFixes, fix), "%s has an unlisted fix: %q", code, fix)
			}
		}
	})
}

package agent

// Notifications spec §13.2 (the approved wording baseline with the N2 lines,
// D64) and VS-2 (no status code on a main line). The sentences below are
// copied from the approved wording file
// docs/internal/specs/notifications-and-chat-system-messages-wording-2026-10-22.md
// (section 1) with the later changes in §13.2, §13.7 and VS-1: the N2 table replaces
// the network split and the stalled sentence, `schema` ends with the one
// allowed "please" sentence, `bad_model` says "Pick a new model", and the fix
// sentences are fixed text (there is no {fix} slot). The Judge time limit has
// no settings screen, so its sentence names the config key (§11.2). Test plan
// T-14.
//
// Each sentence must be one of the code's catalogue sentences, whichever
// variant key holds it. The network and provider_error entries are read by key
// where §13.2 names the key: the N2 keys are retrying, retrying_no_cause,
// retrying_no_provider, final_dns, final_tls and final. A retry sentence for a
// missing cause or provider exists once, under network. The wording of the
// other no-facts forms is not fixed by the baseline and is not asserted here.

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

// judgeConclusionPlain is the plain judge sentence of §13.2.
const judgeConclusionPlain = "The Judge's conclusion could not be fully saved or delivered. " +
	"Check disk space, file permissions and the chat's channel connection, then reload the chat. " +
	"Set Detail level to Verbose in chat settings for details."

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
		`I can't get a reply from the model provider yet.`,
	},
	"provider_error": {
		`{provider} answered with an error: "{provider_says}".`,
		`{provider} answered with an error.`,
		`{provider} returned an error`,
		`{provider} ({host}) answered with an error: "{provider_says}". Fix: retry in a moment; if it repeats, switch model.`,
		`{provider} ({host}) answered with an error. Fix: retry in a moment; if it repeats, switch model.`,
	},
	"provider_stalled": {
		`{provider} ({host}) stopped sending data for {minutes} min, so I ended the call. Fix: retry; if it happens again, switch model.`,
		`{provider} stopped sending data for {minutes} min, so I ended the call. Fix: retry; if it happens again, switch model.`,
		`{provider} can't be reached: it did not answer in time`,
	},
	"content_policy": {`{provider} blocked this request under its content policy: "{provider_says}". Rephrase the request.`},
	"context_too_long": {
		`This conversation is too long for {model}, even after I trimmed older turns. {provider} said: "{provider_says}". Start a new chat, or switch to a model that can hold more text.`,
		`This conversation is too long for {model}, even after I trimmed older turns. Start a new chat, or switch to a model that can hold more text.`,
	},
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
	"turn_canceled":     {`This turn was stopped before it finished.`},
	"turn_timed_out":    {`{provider} didn't answer in time, so I ended the call. Retry; if it repeats, try another model.`},
	"judge_conclusion_failed": {
		`I couldn't save the Judge's conclusion: {reason}. Reload the chat; if it repeats, check disk space.`,
		judgeConclusionPlain,
	},
	"context_window_unknown":    {`{provider} didn't report how much context {model} can hold. Set it under Settings → Limits → Model overrides → Context length.`},
	"bad_model":                 {`{provider} doesn't offer the model {model}: "{provider_says}". Pick a new model in the agent's settings.`},
	"provider_request_rejected": {`{provider} rejected the request for {model}: "{provider_says}". Retry; if it repeats, please report it to the Omnipus.ai team.`},
	"model_route_unavailable":   {`I couldn't connect to {provider} with its saved settings, so nothing was sent. Check the API key and address in Settings → Providers.`},
	"unknown":                   {`This reply failed with an error. {provider} said: "{provider_says}". Retry, or switch model if it repeats.`},
}

// outsideChatBaseline lists the sentences the same codes hold for surfaces
// outside a chat (the §13.2 outside-chat forms, 2026-12-24).
var outsideChatBaseline = map[string][]string{
	"judge_conclusion_failed": {
		`The Judge's conclusion couldn't be saved: {reason}. Reload the chat; if it repeats, check disk space.`,
	},
	"context_too_long": {
		`This conversation is too long for {model}, even after older turns were trimmed. {provider} said: "{provider_says}". Start a new chat, or switch to a model that can hold more text.`,
		`This conversation is too long for {model}, even after older turns were trimmed. Start a new chat, or switch to a model that can hold more text.`,
	},
	"schema": {
		`The request to {provider} could not be processed — a bug in the app, not your input. {provider} said: "{provider_says}". Retry; if it repeats, please report it to the Omnipus.ai team.`,
	},
	"turn_timed_out": {
		`{provider} didn't answer in time, so the call was ended. Retry; if it repeats, try another model.`,
	},
	"model_unavailable": {
		`{model_requested} isn't available right now, so this reply used {model_used}. Check the model in the agent's settings.`,
	},
}

// wordingFixes is the closed list of fix sentences (§13.2).
var wordingFixes = []string{
	"check your network or the provider's address in Settings → Providers.",
	"check your proxy or certificate settings.",
	"check your network or proxy.",
	"retry in a moment; if it repeats, switch model.",
	"retry; if it happens again, switch model.",
}

var wordingQuotes = strings.NewReplacer("’", "'", "‘", "'", "“", `"`, "”", `"`)

// catalogueEntries reads the entries of the generator's input
// (contracts/asyncapi.yaml, components.schemas.LLMError.x-user-messages).
func catalogueEntries(t *testing.T) map[string]map[string]any {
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
	return doc.Components.Schemas["LLMError"].Messages
}

// catalogueText is the sentence an entry holds under path, with typographic
// quotes read as plain ones; "" when the entry holds no text there.
func catalogueText(entry map[string]any, path ...string) string {
	var value any = entry
	for _, key := range path {
		node, ok := value.(map[string]any)
		if !ok {
			return ""
		}
		value = node[key]
	}
	text, _ := value.(string)
	return wordingQuotes.Replace(text)
}

// catalogueSentencesByCode reads every sentence of every entry, whatever key
// holds it. Typographic quotes are read as plain ones.
func catalogueSentencesByCode(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for code, entry := range catalogueEntries(t) {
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

	t.Run("the outside-chat forms are held as outside-chat sentences (§13.2)", func(t *testing.T) {
		entries := catalogueEntries(t)
		for code, wanted := range outsideChatBaseline {
			variants, _ := entries[code]["neutral_variants"].(map[string]any)
			held := []string{catalogueText(entries[code], "neutral")}
			for key := range variants {
				held = append(held, catalogueText(entries[code], "neutral_variants", key))
			}
			for _, sentence := range wanted {
				assert.Contains(t, held, sentence, "%s: outside-chat sentence missing", code)
			}
		}
	})

	// §13.2 row "judge_conclusion_failed, plain (no {reason}; the catalogue
	// message)": one sentence in both voices, and "the catalogue entry has no
	// separate outside-chat form".
	t.Run("the plain judge line is one sentence for both voices (§13.2)", func(t *testing.T) {
		entry := catalogueEntries(t)["judge_conclusion_failed"]
		assert.Equal(t, judgeConclusionPlain, catalogueText(entry, "message"))
		assert.Empty(t, catalogueText(entry, "neutral"), "no separate outside-chat form")
	})

	// S-132: the reader sees these two catalogue sentences whenever other text
	// reaches the line; per_code_facts_1604_test.go reads them from the catalogue.
	t.Run("the plain sentences of a busy and a failing provider are the catalogue messages", func(t *testing.T) {
		entries := catalogueEntries(t)
		for code, sentence := range map[string]string{
			"rate_limited":   `The model provider is temporarily overloaded. Wait a moment, then retry.`,
			"provider_error": `The model provider answered with an error. Retry in a moment; if it repeats, switch model.`,
		} {
			assert.Equal(t, sentence, catalogueText(entries[code], "message"), "%s: plain sentence", code)
		}
	})

	t.Run("no status code on a main line (VS-2)", func(t *testing.T) {
		status := regexp.MustCompile(`\{status\}|\bHTTP [0-9]{3}\b`)
		for code, held := range sentences {
			for _, sentence := range held {
				assert.False(t, status.MatchString(sentence), "%s carries a status code: %s", code, sentence)
			}
		}
	})

	t.Run("a written Fix is one of the listed sentences and nothing names a {fix} slot", func(t *testing.T) {
		written := 0
		for code, held := range sentences {
			for _, sentence := range held {
				assert.NotContains(t, sentence, "{fix}", "%s: {fix} is not a slot", code)
				_, fix, found := strings.Cut(sentence, "Fix: ")
				if !found {
					continue
				}
				written++
				assert.True(t, slices.Contains(wordingFixes, fix), "%s has an unlisted fix: %q", code, fix)
			}
		}
		assert.Positive(t, written, "instrument: the catalogue writes at least one Fix")
	})

	t.Run("the network entry holds the no-facts sentence in both voices and one final variant per cause", func(t *testing.T) {
		network := catalogueEntries(t)["network"]
		assert.Equal(t, `I couldn't reach the model provider. Check your network or proxy, then retry.`,
			catalogueText(network, "message"))
		assert.Equal(t, `The model provider can't be reached. Check your network or proxy, then retry.`,
			catalogueText(network, "neutral"))
		for key, fix := range map[string]string{
			"final_dns": "check your network or the provider's address in Settings → Providers.",
			"final_tls": "check your proxy or certificate settings.",
			"final":     "check your network or proxy.",
		} {
			assert.Equal(t, `I couldn't reach {provider} ({host}): {reason}. Fix: `+fix,
				catalogueText(network, "variants", key), "variant %s", key)
			assert.Equal(t, `{provider} can't be reached: {reason}`,
				catalogueText(network, "neutral_variants", key), "outside-chat variant %s", key)
		}
	})

	t.Run("each retry line is held once under its network key, in both voices", func(t *testing.T) {
		network := catalogueEntries(t)["network"]
		variants, _ := network["variants"].(map[string]any)
		for _, line := range []struct{ key, chat, outside string }{
			{"retrying", `I can't reach {provider}: {reason}.`, `{provider} can't be reached: {reason}`},
			{"retrying_no_cause", `I can't get a reply from {provider} yet.`, `{provider} isn't answering`},
			{"retrying_no_provider", `I can't get a reply from the model provider yet.`, `The model provider isn't answering`},
		} {
			var holding []string
			for name := range variants {
				if catalogueText(network, "variants", name) == line.chat {
					holding = append(holding, name)
				}
			}
			assert.Equal(t, []string{line.key}, holding, "the in-chat sentence of %s", line.key)
			assert.Equal(t, line.outside, catalogueText(network, "neutral_variants", line.key),
				"outside-chat variant %s", line.key)
		}
	})

	t.Run("provider_error keeps only its own retry and final forms (§13.2)", func(t *testing.T) {
		entry := catalogueEntries(t)["provider_error"]
		held := catalogueSentencesByCode(t)["provider_error"]
		require.NotEmpty(t, held, "instrument: the provider_error entry was read")
		for _, key := range []string{"retrying_no_cause", "retrying_no_provider"} {
			assert.Empty(t, catalogueText(entry, "variants", key), "variants.%s belongs to network", key)
			assert.Empty(t, catalogueText(entry, "neutral_variants", key), "neutral_variants.%s belongs to network", key)
		}
		for _, sentence := range []string{
			`I can't get a reply from {provider} yet.`,
			`I can't get a reply from the model provider yet.`,
			`{provider} isn't answering`,
			`The model provider isn't answering`,
		} {
			assert.NotContains(t, held, sentence, "the sentence exists once, under network")
		}
		for _, key := range []string{"retrying", "final"} {
			assert.Equal(t, `{provider} returned an error`, catalogueText(entry, "neutral_variants", key),
				"outside-chat variant %s", key)
		}
		assert.Contains(t, []string{
			`{provider} answered with an error: "{provider_says}".`,
			`{provider} answered with an error.`,
		}, catalogueText(entry, "variants", "retrying"), "variant retrying")
		assert.Contains(t, []string{
			`{provider} ({host}) answered with an error: "{provider_says}". Fix: retry in a moment; if it repeats, switch model.`,
			`{provider} ({host}) answered with an error. Fix: retry in a moment; if it repeats, switch model.`,
		}, catalogueText(entry, "variants", "final"), "variant final")
	})

	// §13.2: `message` is the sentence with no facts, and a sentence that
	// carries a fact is an explicit variant. §13.7: judge_time_limit carries
	// {seconds}. The sentence is the wording file's judge_time_limit row. No
	// settings screen holds this limit (§11.2), so both forms name the key.
	t.Run("the Judge time limit sentence names the config key, not a settings screen (§11.2)", func(t *testing.T) {
		entry := catalogueEntries(t)["judge_time_limit"]
		variants, _ := entry["variants"].(map[string]any)
		held := make([]string, 0, len(variants))
		for key := range variants {
			held = append(held, catalogueText(entry, "variants", key))
		}
		assert.Contains(t, held,
			`The Judge ran out of time ({seconds} s) before it finished checking this work. Raise judge.timeout_sec in config.json, then check again.`)
		plain := catalogueText(entry, "message")
		assert.Contains(t, plain, "judge.timeout_sec", "the no-facts sentence names the key")
		assert.NotContains(t, plain, "{", "the no-facts sentence has no slot")
		assert.NotContains(t, plain, "Settings", "there is no settings screen for this limit")
	})

	t.Run("a refused provider and model pair has its own not_sent form (§13.7)", func(t *testing.T) {
		entry := catalogueEntries(t)["model_unavailable"]
		assert.Equal(t,
			`{model} from {provider} isn't available, so I didn't answer. Pick a new model in the agent's settings and send your message again.`,
			catalogueText(entry, "variants", "not_sent"))
		assert.Equal(t,
			`{model} from {provider} isn't available, so there is no reply. Pick a new model in the agent's settings and send the message again.`,
			catalogueText(entry, "neutral_variants", "not_sent"))
	})

	t.Run("a provider that is not set up has its own not_configured form (§13.7)", func(t *testing.T) {
		entry := catalogueEntries(t)["needs_provider"]
		assert.Equal(t,
			`My provider {provider} isn't set up, so I can't answer. Set it up under Settings → Providers, or pick another model in the agent's settings.`,
			catalogueText(entry, "variants", "not_configured"))
		assert.Equal(t,
			`The agent's provider {provider} isn't set up, so there is no reply. Set it up under Settings → Providers, or pick another model in the agent's settings.`,
			catalogueText(entry, "neutral_variants", "not_configured"))
	})

	t.Run("a stopped turn holds only the plain sentence (§13.7)", func(t *testing.T) {
		held := catalogueSentencesByCode(t)["turn_canceled"]
		require.NotEmpty(t, held, "instrument: the turn_canceled entry was read")
		for _, sentence := range held {
			assert.Equal(t, `This turn was stopped before it finished.`, sentence)
		}
	})

	t.Run("a time-out with no known provider never prints an empty provider slot (§13.7)", func(t *testing.T) {
		entry := catalogueEntries(t)["turn_timed_out"]
		plain := catalogueText(entry, "message")
		require.NotEmpty(t, plain, "instrument: the turn_timed_out entry was read")
		assert.NotContains(t, plain, "{provider}", "the plain sentence is used when the provider is unknown")
		assert.NotContains(t, catalogueText(entry, "neutral"), "{provider}", "the plain outside-chat sentence")
	})
}

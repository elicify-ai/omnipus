package images

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
)

const laneB1MaxModelRunes = 256 // B1 §8, N7.

type laneB1Cause struct {
	name, field, message string
	needsFacts           bool
	apply                func(*config.ImageCreationModel, *ProviderFacts)
}

// The order and exact text are the B1 §2 table with §8 N7 inserted after
// model-required. The test owns this literal oracle independently of code.
var laneB1Causes = []laneB1Cause{
	{"provider blank", "provider", "provider is required", false, func(p *config.ImageCreationModel, _ *ProviderFacts) { p.Provider = " \t " }},
	{"model blank", "model", "model is required", false, func(p *config.ImageCreationModel, _ *ProviderFacts) { p.Model = " \t " }},
	{"model too long", "model", "model must be at most 256 characters", false, func(p *config.ImageCreationModel, _ *ProviderFacts) {
		p.Model = strings.Repeat("界", laneB1MaxModelRunes+1)
	}},
	{"not configured", "provider", "provider not configured", true, func(_ *config.ImageCreationModel, f *ProviderFacts) { f.Configured = false }},
	{"unproven offer", "provider", "provider cannot make pictures", true, func(p *config.ImageCreationModel, _ *ProviderFacts) { p.Provider = "openai" }},
	{"not connected", "provider", "provider not connected", true, func(_ *config.ImageCreationModel, f *ProviderFacts) { f.Connected = false }},
	{"own address", "provider", "provider uses its own address", true, func(_ *config.ImageCreationModel, f *ProviderFacts) { f.OwnAddress = true }},
}

func laneB1PairValue() config.ImageCreationModel {
	return config.ImageCreationModel{Provider: "openrouter", Model: "fixture/uncatalogued-image-id"}
}

func laneB1ReadyFacts() ProviderFacts {
	return ProviderFacts{Configured: true, Connected: true}
}

// #2310 T-05: each refusal independently and every pair in the ordered
// table. The first refusal wins; none of the calls may mutate either pair.
func TestLaneB12310CheckSettingReturnsFirstRefusalForEveryPairOfCauses(t *testing.T) {
	for i, first := range laneB1Causes {
		for j := i; j < len(laneB1Causes); j++ {
			later := laneB1Causes[j]
			name := first.name
			if i != j {
				name += "/over " + later.name
			}
			t.Run(name, func(t *testing.T) {
				next, facts := laneB1PairValue(), laneB1ReadyFacts()
				later.apply(&next, &facts)
				first.apply(&next, &facts)
				if first.field == "model" && first.message == "model is required" && later.field == "model" && i != j {
					// Simultaneously blank and 257 runes; model-required wins.
					next.Model = strings.Repeat(" ", laneB1MaxModelRunes+1)
				}
				old := config.ImageCreationModel{Provider: "minimax-coding-plan", Model: "old-picture"}
				laneB1AssertCheck(t, &old, &next, facts, first.field, first.message, first.needsFacts)
			})
		}
	}
}

func laneB1Snapshot(pair *config.ImageCreationModel) *config.ImageCreationModel {
	if pair == nil {
		return nil
	}
	snapshot := *pair
	return &snapshot
}

func laneB1AssertCheck(t *testing.T, old, next *config.ImageCreationModel, facts ProviderFacts, field, message string, wantFacts bool) {
	t.Helper()
	oldBefore, nextBefore := laneB1Snapshot(old), laneB1Snapshot(next)
	var lookedUp []string
	err := CheckSetting(old, next, func(provider string) ProviderFacts {
		lookedUp = append(lookedUp, provider)
		return facts
	})
	var expected []string
	if wantFacts {
		expected = []string{nextBefore.Provider}
	}
	if !reflect.DeepEqual(lookedUp, expected) {
		t.Errorf("facts lookups = %q, want %q", lookedUp, expected)
	}
	if !reflect.DeepEqual(old, oldBefore) || !reflect.DeepEqual(next, nextBefore) {
		t.Errorf("CheckSetting mutated old/next: got %+v and %+v, want %+v and %+v", old, next, oldBefore, nextBefore)
	}
	if message == "" {
		if err != nil {
			t.Errorf("check returned %T %v, want nil", err, err)
		}
		return
	}
	// The contract returns *SettingError itself, not a wrapper around it.
	e, ok := errors.AsType[*SettingError](err)
	if !ok || e == nil || reflect.TypeOf(err) != reflect.TypeFor[*SettingError]() {
		t.Fatalf("check returned %T %v, want *SettingError{%q, %q}", err, err, field, message)
	}
	if e.Field != field || e.Message != message || e.Error() != message {
		t.Errorf("failure field/message/Error() = %q / %q / %q, want %q / %q / %q", e.Field, e.Message, e.Error(), field, message, message)
	}
}

// The nullable/equality paths win even if the previous state was made
// invalid by manual editing, removal or sign-out. Equal content uses distinct
// pointers so address comparison is not sufficient.
func TestLaneB12310CheckSettingBypassesFactsForClearAndUnchanged(t *testing.T) {
	for _, cause := range laneB1Causes {
		t.Run(cause.name, func(t *testing.T) {
			old, facts := laneB1PairValue(), laneB1ReadyFacts()
			cause.apply(&old, &facts)
			t.Run("clear", func(t *testing.T) { laneB1AssertCheck(t, &old, nil, facts, "", "", false) })
			t.Run("unchanged", func(t *testing.T) { laneB1AssertCheck(t, &old, laneB1Snapshot(&old), facts, "", "", false) })
		})
	}
	laneB1AssertCheck(t, nil, nil, ProviderFacts{}, "", "", false)
	configured := laneB1PairValue()
	laneB1AssertCheck(t, &configured, nil, laneB1ReadyFacts(), "", "", false)
	laneB1AssertCheck(t, &configured, laneB1Snapshot(&configured), laneB1ReadyFacts(), "", "", false)
}

// Either half changing is a new selection, even if the other half matches.
func TestLaneB12310CheckSettingChecksChangesToEitherHalf(t *testing.T) {
	old := laneB1PairValue()
	for _, next := range []config.ImageCreationModel{
		{Provider: old.Provider, Model: "another-image-id"},
		{Provider: "openai-chatgpt", Model: old.Model},
	} {
		t.Run(next.Provider, func(t *testing.T) {
			laneB1AssertCheck(t, &old, &next, ProviderFacts{Configured: true}, "provider", "provider not connected", true)
			laneB1AssertCheck(t, &old, &next, laneB1ReadyFacts(), "", "", true)
		})
	}
}

// S-32: a newly written incomplete pair differs from clearing by null, and
// must not even inspect the key store. Include both true empty and whitespace.
func TestLaneB12310CheckSettingRejectsNewIncompletePairsWithoutFacts(t *testing.T) {
	for _, tc := range []struct {
		name  string
		next  config.ImageCreationModel
		field string
	}{
		{"empty object", config.ImageCreationModel{}, "provider"},
		{"model only", config.ImageCreationModel{Model: "typed-id"}, "provider"},
		{"provider only", config.ImageCreationModel{Provider: "openrouter"}, "model"},
		{"whitespace model", config.ImageCreationModel{Provider: "openrouter", Model: " \t "}, "model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			laneB1AssertCheck(t, nil, &tc.next, laneB1ReadyFacts(), tc.field, tc.field+" is required", false)
		})
	}
}

// S-44 and §8: all three measured offers accept an unknown nonempty model
// id, while a connection with no image offer refuses even with good facts.
func TestLaneB12310CheckSettingAcceptsOnlyProvenProviderRows(t *testing.T) {
	for _, provider := range []string{"openrouter", "openai-chatgpt", "minimax-coding-plan", "openai", "google", "minimax"} {
		t.Run(provider, func(t *testing.T) {
			next := config.ImageCreationModel{Provider: provider, Model: "fixture/uncatalogued-image-id"}
			field, message := "", ""
			if provider == "openai" || provider == "google" || provider == "minimax" {
				field, message = "provider", "provider cannot make pictures"
			}
			laneB1AssertCheck(t, nil, &next, laneB1ReadyFacts(), field, message, true)
		})
	}
}

func TestLaneB12310CheckSettingCountsModelRunesNotBytes(t *testing.T) {
	for _, tc := range []struct {
		name           string
		runes          int
		field, message string
	}{
		{"below", laneB1MaxModelRunes - 1, "", ""},
		{"exactly", laneB1MaxModelRunes, "", ""},
		{"above", laneB1MaxModelRunes + 1, "model", "model must be at most 256 characters"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := config.ImageCreationModel{Provider: "openrouter", Model: strings.Repeat("界", tc.runes)}
			laneB1AssertCheck(t, nil, &next, laneB1ReadyFacts(), tc.field, tc.message, tc.field == "")
		})
	}
}

// T-05: run the real load/clone/save/reload around the common check. The
// route-level placement of this check is a later acceptance row.
func TestLaneB12310UnrelatedSaveKeepsSignedOutModelWithoutLookingUpFacts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	const fixture = `{"version":1,"gateway":{"port":17310},"agents":{"defaults":{"image_creation_model":{"provider":"openai-chatgpt","model":"selected-image-model"}}}}`
	if err := os.WriteFile(path, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	clone, err := before.Clone()
	if err != nil {
		t.Fatal(err)
	}
	want := &config.ImageCreationModel{Provider: "openai-chatgpt", Model: "selected-image-model"}
	if !reflect.DeepEqual(before.Agents.Defaults.ImageCreationModel, want) || !reflect.DeepEqual(clone.Agents.Defaults.ImageCreationModel, want) {
		t.Fatalf("load/clone must preserve the chosen model %+v", want)
	}
	laneB1AssertCheck(t, before.Agents.Defaults.ImageCreationModel, clone.Agents.Defaults.ImageCreationModel,
		ProviderFacts{Configured: true, Connected: false}, "", "", false)
	const nextPort = 17311
	write, err := config.UpdateConfigFile(path, func(doc map[string]any) error {
		gateway, ok := doc["gateway"].(map[string]any)
		if !ok || gateway == nil {
			return errors.New("save fixture must have a gateway object")
		}
		gateway["port"] = nextPort
		return nil
	})
	if err != nil || !write.Committed {
		t.Fatalf("unrelated save: committed=%v, error=%v", write.Committed, err)
	}
	after, err := config.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := after.Agents.Defaults.ImageCreationModel; !reflect.DeepEqual(got, want) || after.Gateway.Port != nextPort {
		t.Errorf("reloaded pair/port = %+v/%d, want %+v/%d", got, after.Gateway.Port, want, nextPort)
	}
}

// FR-08, S-28/29/44, B1 §3: each independent state cause and each two-cause
// overlap. Configured=false and absent offer are separate inputs with the
// same output so neither may be dropped from the check.
func TestLaneB12310SettingStateReturnsTheEarliestUnavailableReason(t *testing.T) {
	states := []struct {
		cause  int
		reason string
	}{
		{3, "provider_missing"}, {4, "provider_missing"}, {5, "not_connected"}, {6, "address_changed"},
	}
	for i, first := range states {
		for j := i; j < len(states); j++ {
			later := states[j]
			name := laneB1Causes[first.cause].name
			if i != j {
				name += "/over " + laneB1Causes[later.cause].name
			}
			t.Run(name, func(t *testing.T) {
				p, facts := laneB1PairValue(), laneB1ReadyFacts()
				laneB1Causes[later.cause].apply(&p, &facts)
				laneB1Causes[first.cause].apply(&p, &facts)
				if state, reason := SettingState(p.Provider, facts); state != "unavailable" || reason != first.reason {
					t.Errorf("state/reason = %q/%q; want unavailable/%q", state, reason, first.reason)
				}
			})
		}
	}
	for _, provider := range []string{"openrouter", "openai-chatgpt", "minimax-coding-plan"} {
		t.Run(provider+" ready", func(t *testing.T) {
			if state, reason := SettingState(provider, laneB1ReadyFacts()); state != "ready" || reason != "" {
				t.Errorf("state/reason = %q/%q; want ready and empty reason", state, reason)
			}
		})
	}
}

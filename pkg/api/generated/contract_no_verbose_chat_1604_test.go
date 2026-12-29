// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package generated_test

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
)

// The "Verbose chat" switch is replaced by the Detail level setting
// (Normal / Verbose / Debug), notifications spec #1604 landing 2, FR-L2-6 and
// DOC-02. A person-visible sentence that still tells people to open
// "Verbose chat" points to a setting that no longer exists.
//
// Person-visible contract text is the x-user-messages catalogue (every string
// in it except the attribution label), in every contract file that carries one,
// plus its two generated forms: the Go maps and the TypeScript catalogue.
// Schema descriptions are developer text and are not checked here.

const noVerboseChatRetiredName = "verbose chat"

// noVerboseChatRepoRoot returns the repository root from this file's location
// (pkg/api/generated → three folders up).
func noVerboseChatRepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok, "runtime.Caller failed")
	return filepath.Join(filepath.Dir(file), "..", "..", "..")
}

// noVerboseChatCollect appends every person-visible string below an
// x-user-messages mapping to out, labelled by its path. The attribution value
// is a closed enum label, not a sentence, and is skipped.
func noVerboseChatCollect(node any, path string, out map[string]string) {
	switch v := node.(type) {
	case map[string]any:
		for k, child := range v {
			if k == "attribution" {
				continue
			}
			noVerboseChatCollect(child, path+"."+k, out)
		}
	case []any:
		for i, child := range v {
			noVerboseChatCollect(child, path+"["+strconv.Itoa(i)+"]", out)
		}
	case string:
		out[path] = v
	}
}

// noVerboseChatFind walks a parsed YAML document and collects the texts of
// every x-user-messages mapping found at any depth. It returns how many
// catalogues it found.
func noVerboseChatFind(node any, path string, out map[string]string) int {
	found := 0
	switch v := node.(type) {
	case map[string]any:
		for k, child := range v {
			if k == "x-user-messages" {
				noVerboseChatCollect(child, path+"."+k, out)
				found++
				continue
			}
			found += noVerboseChatFind(child, path+"."+k, out)
		}
	case []any:
		for _, child := range v {
			found += noVerboseChatFind(child, path, out)
		}
	}
	return found
}

func TestContract_PersonVisibleTexts_NoVerboseChat(t *testing.T) {
	root := noVerboseChatRepoRoot(t)

	schemaFiles, err := filepath.Glob(filepath.Join(root, "contracts", "components", "schemas", "*.yaml"))
	require.NoError(t, err)
	files := make([]string, 0, 2+len(schemaFiles))
	files = append(files,
		filepath.Join(root, "contracts", "asyncapi.yaml"),
		filepath.Join(root, "contracts", "openapi.yaml"),
	)
	files = append(files, schemaFiles...)

	texts := map[string]string{}
	catalogues := 0
	for _, f := range files {
		raw, err := os.ReadFile(f)
		require.NoError(t, err, "read %s", f)
		var doc any
		require.NoError(t, yaml.Unmarshal(raw, &doc), "parse %s", f)
		rel, _ := filepath.Rel(root, f)
		catalogues += noVerboseChatFind(doc, rel, texts)
	}

	// Instrument: LLMError.yaml, LLMErrorReplay.yaml and the two inline copies
	// in asyncapi.yaml each carry the catalogue. Fewer means the walk missed
	// one and the check below would pass on nothing.
	require.GreaterOrEqual(t, catalogues, 4, "instrument: expected the 4 x-user-messages copies")
	require.NotEmpty(t, texts, "instrument: no person-visible contract text collected")

	var bad []string
	for p, s := range texts {
		if strings.Contains(strings.ToLower(s), noVerboseChatRetiredName) {
			bad = append(bad, p+": "+s)
		}
	}
	sort.Strings(bad)
	require.Empty(t, bad, "person-visible contract text still names the retired Verbose chat setting; point to the Detail level instead (FR-L2-6)")
}

func TestGenerated_PersonVisibleTexts_NoVerboseChat(t *testing.T) {
	var bad []string
	check := func(label, s string) {
		if strings.Contains(strings.ToLower(s), noVerboseChatRetiredName) {
			bad = append(bad, label+": "+s)
		}
	}

	require.NotEmpty(t, gen.LLMErrorUserMessages, "instrument: generated Go catalogue is empty")
	for code, s := range gen.LLMErrorUserMessages {
		check("LLMErrorUserMessages."+code, s)
	}
	for code, s := range gen.LLMErrorProviderMessages {
		check("LLMErrorProviderMessages."+code, s)
	}
	for code, vs := range gen.LLMErrorMessageVariants {
		for k, s := range vs {
			check("LLMErrorMessageVariants."+code+"."+k, s)
		}
	}
	for code, s := range gen.LLMErrorNeutralMessages {
		check("LLMErrorNeutralMessages."+code, s)
	}
	for code, vs := range gen.LLMErrorNeutralVariants {
		for k, s := range vs {
			check("LLMErrorNeutralVariants."+code+"."+k, s)
		}
	}

	// The TypeScript catalogue holds only generated copy; any line naming the
	// retired setting there is person-visible text.
	ts := filepath.Join(noVerboseChatRepoRoot(t), "src", "lib", "api", "generated", "llm-error-messages.ts")
	raw, err := os.ReadFile(ts)
	require.NoError(t, err, "read %s", ts)
	require.Contains(t, string(raw), "provider_empty_reply", "instrument: %s does not look like the catalogue", ts)
	for i, line := range strings.Split(string(raw), "\n") {
		check("llm-error-messages.ts:"+strconv.Itoa(i+1), line)
	}

	sort.Strings(bad)
	require.Empty(t, bad, "generated person-visible text still names the retired Verbose chat setting (FR-L2-6)")
}

package upgradefix

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Everything in this file is a pure detector: it looks for shapes the spec
// forbids (an old-shape value left behind, a file named after the upgrade, a
// file written twice, a partial document) and never computes an expected
// product value. Each detector has a positive control in the tests that use it.

// oldTrustWords are the three pre-release trust words (C-3).
var oldTrustWords = []string{"block_unverified", "warn_unverified", "allow_all"}

// upgradeFileWords are the words no file or written path may carry: the
// founder rule 2026-11-28 allows no upgrade marker, ledger, snapshot, lock,
// done check or pending flag.
var upgradeFileWords = []string{"upgrade", "ledger", "snapshot", "migration", "marker", "pending"}

// OldConfigValues lists the old-shape values a config.json document still
// holds (the C-19 triggers plus the retired marker object). Empty means the
// document is clean.
func OldConfigValues(cfg map[string]any) []string {
	var found []string
	if _, ok := Path(cfg, "tools", "manifest", "compressed").(bool); ok {
		found = append(found, "tools.manifest.compressed")
	}
	if _, ok := Path(cfg, "tools", "manifest", "preview_all_lazy").(bool); ok {
		found = append(found, "tools.manifest.preview_all_lazy")
	}
	servers, _ := Path(cfg, "tools", "mcp", "servers").(map[string]any)
	for id, raw := range servers {
		if server, ok := raw.(map[string]any); ok {
			if _, has := server["deferred"]; has {
				found = append(found, "tools.mcp.servers."+id+".deferred")
			}
		}
	}
	if trust, ok := Path(cfg, "sandbox", "skill_trust").(string); ok && slices.Contains(oldTrustWords, trust) {
		found = append(found, "sandbox.skill_trust="+trust)
	}
	if skill, has := Child(Child(cfg, "sandbox"), "tool_policies")["Skill"]; has && skill != "allow" {
		found = append(found, fmt.Sprintf("sandbox.tool_policies.Skill=%v", skill))
	}
	if Path(cfg, "sandbox", "migrations") != nil {
		found = append(found, "sandbox.migrations")
	}
	slices.Sort(found)
	return found
}

// OldRecordValues lists the old-shape value an agent record still holds: any
// per-agent Skill tool value.
func OldRecordValues(record map[string]any) []string {
	if policies := Child(Child(Child(record, "tools"), "builtin"), "policies"); policies != nil {
		if _, has := policies["Skill"]; has {
			return []string{"tools.builtin.policies.Skill"}
		}
	}
	return nil
}

// CleanEndStateProblems checks the clean end state of Scenario S-110: config.json
// holds none of the old keys, no agent record holds a Skill tool value, and no
// path under the data folder is named after the upgrade. files maps relative
// names to bytes for config.json and every entities/agents/*.json record;
// names is every relative path of the folder.
func CleanEndStateProblems(files map[string][]byte, names []string) []string {
	var problems []string
	for rel, raw := range files {
		var doc map[string]any
		if err := json.Unmarshal(raw, &doc); err != nil {
			problems = append(problems, rel+" is not a whole JSON document: "+err.Error())
			continue
		}
		if rel == ConfigRel {
			for _, old := range OldConfigValues(doc) {
				problems = append(problems, "config.json still holds "+old)
			}
		} else {
			for _, old := range OldRecordValues(doc) {
				problems = append(problems, rel+" still holds "+old)
			}
		}
	}
	for _, name := range names {
		if word := upgradeWord(name); word != "" {
			problems = append(problems, "a path is named after the upgrade ("+word+"): "+name)
		}
	}
	slices.Sort(problems)
	return problems
}

// upgradeWord returns the forbidden word a path is named after, or "". A file
// inside a ".git" folder is not looked at: the real workspace mount creates a
// hidden evidence repository there (component gitevidence, with a file named
// omnipus-gitevidence.marker) that belongs to the workspace, not to the
// upgrade. Only a whole path segment equal to ".git" counts, so a folder such
// as ".github" or "not.git" is still looked at.
func upgradeWord(name string) string {
	for _, segment := range strings.Split(filepath.ToSlash(name), "/") {
		if segment == ".git" {
			return ""
		}
	}
	lower := strings.ToLower(filepath.Base(name))
	for _, word := range upgradeFileWords {
		if strings.Contains(lower, word) {
			return word
		}
	}
	return ""
}

// WriteRules says how many times each path may be written across the starts
// being checked (a path not listed may not be written more than once).
type WriteRules struct {
	// MaxPerPath overrides the default of one write per path.
	MaxPerPath map[string]int
}

// WriteProblems checks a sequence of atomic writes against the founder rule
// and C-19: each JSON write is one whole valid document, an old-shape value is
// never part of a written document of config.json or an agent record (the one
// write is the complete conversion, not "new values first, old keys later"),
// no written path is named after the upgrade, and no path is written more
// often than allowed.
func WriteProblems(writes []WriteRecord, rules WriteRules) []string {
	var problems []string
	counts := map[string]int{}
	for _, w := range writes {
		counts[w.Path]++
		if word := upgradeWord(w.Path); word != "" {
			problems = append(problems, fmt.Sprintf("write %d is to a path named after the upgrade (%s): %s", w.N, word, w.Path))
		}
		if !strings.HasSuffix(w.Path, ".json") {
			continue
		}
		var doc map[string]any
		if err := json.Unmarshal(w.Payload, &doc); err != nil {
			problems = append(problems, fmt.Sprintf("write %d to %s is not one whole JSON document: %v", w.N, w.Path, err))
			continue
		}
		switch {
		case w.Path == ConfigRel:
			for _, old := range OldConfigValues(doc) {
				problems = append(problems, fmt.Sprintf("write %d to config.json still holds %s (the conversion is not one whole write)", w.N, old))
			}
		case strings.HasPrefix(w.Path, "entities/agents/"):
			for _, old := range OldRecordValues(doc) {
				problems = append(problems, fmt.Sprintf("write %d to %s still holds %s (the conversion is not one whole write)", w.N, w.Path, old))
			}
		}
	}
	for path, n := range counts {
		limit := 1
		if v, ok := rules.MaxPerPath[path]; ok {
			limit = v
		}
		if n > limit {
			problems = append(problems, fmt.Sprintf("%s was written %d times, at most %d allowed", path, n, limit))
		}
	}
	slices.Sort(problems)
	return problems
}

// WrittenPaths lists the paths of writes, in order.
func WrittenPaths(writes []WriteRecord) []string {
	paths := make([]string, 0, len(writes))
	for _, w := range writes {
		paths = append(paths, w.Path)
	}
	return paths
}

// UpgradeDiagnostics returns the Warn and Error lines that concern the
// skill-permission conversion: they mention skill permissions, an agent
// record, the skill maps, the trust value or a stray temp file. A row whose
// <diagnostic> column says "none" requires an empty result.
func UpgradeDiagnostics(lines []LogLine) []LogLine {
	topics := []string{"skill permissions", "entities/agents", "skill_policies", "skill_visibility", "tool_visibility", "skill_trust", ".tmp-", "upgrade"}
	var out []LogLine
	for _, line := range lines {
		if line.Level != "warn" && line.Level != "error" {
			continue
		}
		lower := line.Text()
		for _, topic := range topics {
			if strings.Contains(lower, topic) {
				out = append(out, line)
				break
			}
		}
	}
	return out
}

// Text is what a diagnostic search looks at, lower case: the message and
// every field of the log line, but not its time stamp, level or caller. The
// caller is the source file of the log call; it says where the line was
// written, not what it reports, so a file name must never make a line match a
// topic.
func (l LogLine) Text() string {
	var entry map[string]any
	if err := json.Unmarshal([]byte(l.Raw), &entry); err != nil {
		return strings.ToLower(l.Raw)
	}
	keys := make([]string, 0, len(entry))
	for key := range entry {
		if key == "time" || key == "caller" || key == "level" {
			continue
		}
		keys = append(keys, key)
	}
	slices.Sort(keys)
	var text strings.Builder
	for _, key := range keys {
		text.WriteString(key)
		text.WriteByte('=')
		if value, ok := entry[key].(string); ok {
			text.WriteString(value)
		} else {
			encoded, _ := json.Marshal(entry[key])
			text.Write(encoded)
		}
		text.WriteByte('\n')
	}
	return strings.ToLower(text.String())
}

// LinesMentioning returns the lines of the given level (lower case) whose
// message and fields hold every one of the words (case-insensitive).
func LinesMentioning(lines []LogLine, level string, words ...string) []LogLine {
	var out []LogLine
	for _, line := range lines {
		if line.Level != level {
			continue
		}
		lower := line.Text()
		all := true
		for _, word := range words {
			if !strings.Contains(lower, strings.ToLower(word)) {
				all = false
				break
			}
		}
		if all {
			out = append(out, line)
		}
	}
	return out
}

// JSONEqual reports whether two JSON documents are equal as values (key order
// and spacing do not count).
func JSONEqual(a, b []byte) bool {
	var left, right any
	if json.Unmarshal(a, &left) != nil || json.Unmarshal(b, &right) != nil {
		return false
	}
	return reflect.DeepEqual(left, right)
}

// Clone returns a deep copy of a parsed document.
func Clone(t testing.TB, doc map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("clone a document: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("clone a document: %v", err)
	}
	return out
}

// Set stores value at the key path, creating objects on the way.
func Set(root map[string]any, value any, keys ...string) {
	current := root
	for _, key := range keys[:len(keys)-1] {
		next, ok := current[key].(map[string]any)
		if !ok {
			next = map[string]any{}
			current[key] = next
		}
		current = next
	}
	current[keys[len(keys)-1]] = value
}

// Delete removes the key path (nothing happens when a step is absent).
func Delete(root map[string]any, keys ...string) {
	current := root
	for _, key := range keys[:len(keys)-1] {
		next, ok := current[key].(map[string]any)
		if !ok {
			return
		}
		current = next
	}
	delete(current, keys[len(keys)-1])
}

// Marshal encodes a document compactly (a fixture literal for a variant).
func Marshal(t testing.TB, doc map[string]any) string {
	t.Helper()
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(doc); err != nil {
		t.Fatalf("encode a document: %v", err)
	}
	return strings.TrimSpace(buf.String())
}

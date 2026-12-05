package upgradefix

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Everything in this file is a pure helper: it reads, compares and edits
// documents and logs, and never computes an expected product value. The
// expected values stay in the tests, written from the spec.

// WrittenPaths lists the paths of writes, in order.
func WrittenPaths(writes []WriteRecord) []string {
	paths := make([]string, 0, len(writes))
	for _, w := range writes {
		paths = append(paths, w.Path)
	}
	return paths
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

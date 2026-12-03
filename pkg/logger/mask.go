package logger

import (
	"encoding/base64"
	"math/bits"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

// MaskReplacement is the marker every §15.1 rule writes in place of the text
// it removes (notifications spec §15.1, rules M1–M6). Exported so a caller
// that shortens masked text can avoid cutting through it.
const MaskReplacement = "[redacted]"

const maskReplacement = MaskReplacement

// maskValueSet is the registered-credential set MaskSecretText reads for its
// M1 (exact value) and M2 (value split by whitespace) rules. pkg/config
// publishes it next to the log replacer (SetSensitiveMaskValues), from the
// same value list, so the two can never disagree about what is a credential.
type maskValueSet struct {
	exact *strings.Replacer
	split []*regexp.Regexp
}

var sensitiveMaskValues atomic.Pointer[maskValueSet]

// SetSensitiveMaskValues installs values as the credential set MaskSecretText
// masks, replacing the previous set, and returns a func that restores it.
// Values of three bytes or fewer are skipped, the same floor the log replacer
// uses (pkg/config/security.go::sensitiveReplacementPairs).
func SetSensitiveMaskValues(values []string) (restore func()) {
	kept := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, v := range values {
		if len(v) <= 3 {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		kept = append(kept, v)
	}
	var next *maskValueSet
	if len(kept) > 0 {
		// Longest first, so a value that contains another is replaced whole.
		sort.Slice(kept, func(i, j int) bool { return len(kept[i]) > len(kept[j]) })
		pairs := make([]string, 0, 2*len(kept))
		split := make([]*regexp.Regexp, 0, len(kept))
		for _, v := range kept {
			pairs = append(pairs, v, maskReplacement)
			split = append(split, splitValuePattern(v))
		}
		next = &maskValueSet{exact: strings.NewReplacer(pairs...), split: split}
	}
	prev := sensitiveMaskValues.Swap(next)
	return func() { sensitiveMaskValues.Store(prev) }
}

// splitValuePattern matches v with any run of whitespace (a line break
// included) between any two of its characters — rule M2.
func splitValuePattern(v string) *regexp.Regexp {
	var b strings.Builder
	first := true
	for _, r := range v {
		if !first {
			b.WriteString(`\s*`)
		}
		first = false
		b.WriteString(regexp.QuoteMeta(string(r)))
	}
	return regexp.MustCompile(b.String())
}

// maskSecretKeys are the JSON and query key names whose values M3 masks.
const maskSecretKeys = `(?:api_key|apikey|key|token|access_token|refresh_token|secret|password|x-api-key)`

var (
	// M3 — authentication carriers.
	maskAuthHeader = regexp.MustCompile(`(?i)((?:proxy-)?authorization\s*:\s*)[^\r\n]+`)
	// The whole token after "Bearer", whatever its length or characters; it
	// ends at whitespace, a quote or a backslash (so a JSON string stays valid).
	maskBearer = regexp.MustCompile(`(?i)\b(bearer\s+)[^\s"'\\]+`)
	// A base64 word after "Basic"; maskBasicToken decides whether it is a
	// credential or prose.
	maskBasic = regexp.MustCompile(`(?i)\b(basic)(\s+)([A-Za-z0-9+/]+={0,2})`)
	// A secret-named JSON key at an escaping depth up to maxJSONEscapeDepth:
	// its two quotes carry the same run of backslashes — none in plain JSON,
	// one once escaped ({\"password\":…}), three twice escaped, and so on.
	// The colon and the value after it are found by maskJSONSecretValues.
	maskJSONKey     = regexp.MustCompile(`(?i)(\\*)"` + maskSecretKeys + `(\\*)"`)
	maskQuerySecret = regexp.MustCompile(
		`(?i)(^|[^A-Za-z0-9_-])(` + maskSecretKeys + `=)[^&\s"']+`)
	// M4 — key-shaped tokens: the existing sk- shape and the JWT shape.
	maskKeyShaped = regexp.MustCompile(`sk-[A-Za-z0-9][A-Za-z0-9_-]{4,}`)
	maskJWT       = regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)
	// M5 — a partial echo anchored on a known key prefix. The prefix must start
	// a token, so ordinary words that merely contain "sk-" ("task-1") are kept.
	maskPrefixed = regexp.MustCompile(
		`(^|[^A-Za-z0-9_])((?:sk-ant-|sk-proj-|sk-or-|sk-|xai-|gsk_|AIza|ghp_|github_pat_|hf_)[A-Za-z0-9_*.…-]+)`)
	// M6 — long opaque runs; the letters-and-digits test is applied per match.
	maskOpaqueRun = regexp.MustCompile(`[A-Za-z0-9_-]{24,}`)
)

// MaskSecretText applies the notifications spec §15.1 masking contract to s,
// rules M1–M6 in order:
//
//	M1 every registered credential value;
//	M2 a registered value split by whitespace or a line break;
//	M3 authentication carriers (Authorization / Proxy-Authorization header
//	   values, the whole token after Bearer, a credential-shaped word after
//	   Basic (maskBasicToken), the values of the named JSON keys — strings,
//	   numbers and other literals, at an escaping depth up to 16
//	   (maskJSONSecretValues) — and query keys);
//	M4 sk- key shapes and JWTs;
//	M5 partial echoes anchored on a known key prefix;
//	M6 runs of 24 or more [A-Za-z0-9_-] characters mixing letters and digits.
//
// Every match becomes "[redacted]". The known limit (D82) is deliberate: a short
// fragment with no known prefix and fewer than 24 characters is kept as
// written, because it cannot be told apart from ordinary text.
//
// ok is false when masking itself failed (a panic in a rule); the caller must
// then drop the text rather than show it (§15.1, last paragraph). Invalid UTF-8
// is repaired before masking, never passed through.
func MaskSecretText(s string) (masked string, ok bool) {
	if s == "" {
		return "", true
	}
	defer func() {
		if r := recover(); r != nil {
			masked, ok = "", false
		}
	}()
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	if set := sensitiveMaskValues.Load(); set != nil {
		s = set.exact.Replace(s)
		if strings.IndexFunc(s, unicode.IsSpace) >= 0 {
			for _, re := range set.split {
				s = re.ReplaceAllString(s, maskReplacement)
			}
		}
	}
	s = maskAuthHeader.ReplaceAllString(s, "${1}"+maskReplacement)
	s = maskBearer.ReplaceAllString(s, "${1}"+maskReplacement)
	s = maskBasic.ReplaceAllStringFunc(s, maskBasicToken)
	s = maskJSONSecretValues(s)
	s = maskQuerySecret.ReplaceAllString(s, "${1}${2}"+maskReplacement)
	s = maskKeyShaped.ReplaceAllString(s, maskReplacement)
	s = maskJWT.ReplaceAllString(s, maskReplacement)
	s = maskPrefixed.ReplaceAllString(s, "${1}"+maskReplacement)
	s = maskOpaqueRun.ReplaceAllStringFunc(s, func(run string) string {
		if hasLetterAndDigit(run) {
			return maskReplacement
		}
		return run
	})
	return s, true
}

// maskBasicToken masks the base64 word after "Basic" unless it reads as
// prose. The narrow rule: the word is masked when it decodes as base64 to
// printable text containing ":" (a user:password pair, e.g. "ajoq" is
// "j:*"), or when it contains a digit, "+", "/" or "=", or mixes lower case
// with an upper-case letter after its first character (dXNlcg). An ordinary
// word ("Basic settings", "Basic Plan", "Basic HTTP") meets neither test and
// is kept, so sentences are not rewritten. A Basic credential in an
// Authorization or Proxy-Authorization header is masked whole by the header
// rule before this runs.
func maskBasicToken(match string) string {
	parts := maskBasic.FindStringSubmatch(match)
	if len(parts) != 4 || !basicCredentialShaped(parts[3]) {
		return match
	}
	return parts[1] + parts[2] + maskReplacement
}

func basicCredentialShaped(word string) bool {
	if decodesToUserPass(word) || strings.ContainsAny(word, "0123456789+/=") {
		return true
	}
	lower, innerUpper := false, false
	for i := 0; i < len(word); i++ {
		c := word[i]
		switch {
		case c >= 'a' && c <= 'z':
			lower = true
		case c >= 'A' && c <= 'Z' && i > 0:
			innerUpper = true
		}
	}
	return lower && innerUpper
}

// decodesToUserPass reports whether word is base64 (padding optional) for
// valid UTF-8 text whose characters are all printable and which contains
// ":" — the user:password form of a Basic credential (RFC 7617 allows UTF-8).
func decodesToUserPass(word string) bool {
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(word, "="))
	if err != nil || len(raw) == 0 || !utf8.Valid(raw) {
		return false
	}
	colon := false
	for _, r := range string(raw) {
		if !unicode.IsPrint(r) {
			return false
		}
		if r == ':' {
			colon = true
		}
	}
	return colon
}

// maskJSONSecretValues masks the value of every secret-named JSON key
// (maskSecretKeys), at an escaping depth up to maxJSONEscapeDepth (16): plain
// JSON, JSON quoted once inside a string ({\"password\":\"…\"}), twice, and
// so on. JSON whitespace around the colon is skipped in its physical form and
// in its escaped form at the key's depth (skipJSONSpace). A string value is
// masked up to its own closing quote — the first quote escaped at the key's
// depth, never a quote escaped deeper inside the value — so neighbouring
// fields stay intact and the text stays valid at that depth. An array or
// object value is masked whole, brackets included. A number, true, false,
// null or other bare literal is masked up to the next delimiter. An
// unterminated string or container (the text was cut) is masked to the end.
// A value that already starts with the marker is left as it is, so masking
// twice changes nothing.
func maskJSONSecretValues(s string) string {
	locs := maskJSONKey.FindAllStringSubmatchIndex(s, -1)
	if len(locs) == 0 {
		return s
	}
	var b strings.Builder
	last := 0
	for _, m := range locs {
		if m[0] < last {
			continue // inside a value already masked
		}
		depth := jsonEscapeDepth(m[3] - m[2])
		if depth < 0 || jsonEscapeDepth(m[5]-m[4]) != depth {
			continue
		}
		i := skipJSONSpace(s, m[1], depth)
		if i >= len(s) || s[i] != ':' {
			continue
		}
		start, end := jsonValueSpan(s, skipJSONSpace(s, i+1, depth), depth)
		if end <= start {
			continue
		}
		b.WriteString(s[last:start])
		b.WriteString(maskReplacement)
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

// maxJSONEscapeDepth bounds the escaping depth maskJSONSecretValues follows;
// depth d puts 2^d-1 backslashes before each quote.
const maxJSONEscapeDepth = 16

// jsonEscapeDepth is the escaping depth whose quote is preceded by a run of n
// backslashes: a quote at depth d carries 2^d-1 of them, and literal
// backslashes in front add multiples of 2^(d+1), so d is the number of
// trailing one bits of n. -1 past maxJSONEscapeDepth.
func jsonEscapeDepth(n int) int {
	d := bits.TrailingZeros(uint(n + 1))
	if d > maxJSONEscapeDepth {
		return -1
	}
	return d
}

// skipJSONSpace returns the index of the first byte at or after i that is not
// JSON whitespace at escaping depth depth. Physical space, tab, CR and LF are
// skipped at every depth; from depth 1 on, so are their escaped forms at that
// depth: 2^(depth-1) backslashes then n, r or t, or u0009, u000a, u000d or
// u0020.
func skipJSONSpace(s string, i, depth int) int {
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
			i++
			continue
		}
		if depth == 0 {
			return i
		}
		esc := 1 << (depth - 1)
		j := i
		for j < len(s) && s[j] == '\\' {
			j++
		}
		if j-i != esc || j >= len(s) {
			return i
		}
		switch {
		case s[j] == 'n' || s[j] == 'r' || s[j] == 't':
			i = j + 1
		case s[j] == 'u' && j+5 <= len(s) && escapedJSONSpaceHex[strings.ToLower(s[j+1:j+5])]:
			i = j + 5
		default:
			return i
		}
	}
	return i
}

var escapedJSONSpaceHex = map[string]bool{"0009": true, "000a": true, "000d": true, "0020": true}

// jsonValueSpan returns the byte span of the JSON value starting at i, at
// escaping depth depth: the content of a string value (without its quotes),
// a whole array or object (jsonContainerEnd), or a bare literal.
func jsonValueSpan(s string, i, depth int) (start, end int) {
	quote := 1<<depth - 1 // backslashes before a quote at this depth
	run := 0
	for i+run < len(s) && s[i+run] == '\\' {
		run++
	}
	if run == quote && i+run < len(s) && s[i+run] == '"' {
		start = i + run + 1
		period := 2 * (quote + 1)
		n := 0
		for j := start; j < len(s); j++ {
			switch s[j] {
			case '\\':
				n++
				continue
			case '"':
				if n%period == quote {
					return start, j - quote
				}
			}
			n = 0
		}
		return start, len(s)
	}
	if strings.HasPrefix(s[i:], maskReplacement) {
		return i, i // already masked
	}
	if i < len(s) && (s[i] == '[' || s[i] == '{') {
		return i, jsonContainerEnd(s, i, quote)
	}
	end = i
	for end < len(s) && !strings.ContainsRune(" \t\r\n,}]\\\"", rune(s[end])) {
		end++
	}
	return i, end
}

// jsonContainerEnd returns the index just past the array or object opening at
// i, whose quotes carry quote backslashes: brackets are counted outside
// strings only, and a string opens and closes on a quote escaped at the
// container's depth (the string path's rule), so brackets and deeper-escaped
// quotes inside a string are skipped. A container that never closes (the
// text was cut) runs to the end of the text.
func jsonContainerEnd(s string, i, quote int) int {
	period := 2 * (quote + 1)
	level, n, inString := 0, 0, false
	for j := i; j < len(s); j++ {
		c := s[j]
		if c == '\\' {
			n++
			continue
		}
		switch {
		case c == '"':
			if n%period == quote {
				inString = !inString
			}
		case inString:
		case c == '[' || c == '{':
			level++
		case c == ']' || c == '}':
			level--
			if level == 0 {
				return j + 1
			}
		}
		n = 0
	}
	return len(s)
}

func hasLetterAndDigit(s string) bool {
	letter, digit := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			digit = true
		case (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'):
			letter = true
		}
		if letter && digit {
			return true
		}
	}
	return false
}

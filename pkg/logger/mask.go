package logger

import (
	"encoding/base64"
	"fmt"
	"math"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/testseam"
)

// MaskReplacement is the marker every §15.1 rule writes in place of the text
// it removes (notifications spec §15.1, rules M1–M6). Exported so a caller
// that shortens masked text can avoid cutting through it.
const MaskReplacement = "[redacted]"

const maskReplacement = MaskReplacement

// sharedFilterMarker is the marker the shared credential filter
// (pkg/config/security.go::sensitiveReplacementPairs) writes in place of a
// registered value. Text that passed that filter before reaching the
// notification masker carries it; MaskSecretTextOrFailure shows it as
// maskReplacement (notifications spec §15.1, CA ruling 2026-12-05).
const sharedFilterMarker = "[FILTERED]"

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
		pairs := make([]string, 0, maskPairsCap(len(kept)))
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

// maskPairsCap is the capacity for n value/replacement pairs (two entries
// each), checked: a count whose double does not fit in an int, or a negative
// one, gets 0 and append grows the slice instead (CodeQL
// go/allocation-size-overflow).
func maskPairsCap(n int) int {
	if n < 0 || n > math.MaxInt/2 {
		return 0
	}
	return 2 * n
}

// splitValueGap is what may stand between two characters of a registered
// value under rule M2: whitespace (a line break included), or a line break
// or tab written as an escape — \n, \r, \t or \u000a, \u000d, \u0009 —
// behind one or more backslashes, as text nested in JSON writes it
// (notifications spec §15.1 M2, §13.3 row 15).
const splitValueGap = `(?:\s|\\+(?:[nrt]|u000[9aAdD]))*`

// splitValuePattern matches v with any run of whitespace or written line
// break between any two of its characters — rule M2.
func splitValuePattern(v string) *regexp.Regexp {
	var b strings.Builder
	first := true
	for _, r := range v {
		if !first {
			b.WriteString(splitValueGap)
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
	// A whole JSON key name (escapes decoded) that is secret-named; the key
	// and its value are found by maskJSONSecretValues.
	maskSecretKeyName = regexp.MustCompile(`(?i)^` + maskSecretKeys + `$`)
	maskQuerySecret   = regexp.MustCompile(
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
//	   numbers, other literals, lists and objects, quoted up to 16 levels
//	   deep in any escape spelling (maskJSONSecretValues) — query keys, and
//	   everything before the "@" of an address; its host and port are kept);
//	M4 sk- key shapes and JWTs;
//	M5 partial echoes anchored on a known key prefix;
//	M6 runs of 24 or more [A-Za-z0-9_-] characters mixing letters and digits.
//
// Every match becomes "[redacted]". Last, the shared credential filter's
// "[FILTERED]" marker is shown as "[redacted]" too. The known limit (D82) is deliberate: a short
// fragment with no known prefix and fewer than 24 characters is kept as
// written, because it cannot be told apart from ordinary text.
//
// ok is false when masking itself failed (a panic in a rule); the caller must
// then drop the text rather than show it (§15.1, last paragraph). Invalid UTF-8
// is repaired before masking, never passed through. A caller that logs the
// failure uses MaskSecretTextOrFailure to learn why.
func MaskSecretText(s string) (masked string, ok bool) {
	masked, failure := MaskSecretTextOrFailure(s)
	return masked, failure == nil
}

// MaskError says why masking failed without carrying the text: the type of
// the panic a rule raised and the stack where it was raised. The panic value
// itself is not kept, because a rule's panic message may quote the text.
type MaskError struct {
	PanicType string
	Stack     string
}

// Error names the panic type only.
func (f *MaskError) Error() string {
	return "masking failed: a rule panicked with a " + f.PanicType
}

// MaskSecretTextOrFailure is MaskSecretText that reports a failure as a
// MaskError (nil on success) instead of ok, so the caller's one ERROR can
// carry the panic type and stack (never the text). On failure masked is "".
func MaskSecretTextOrFailure(s string) (masked string, failure *MaskError) {
	if s == "" {
		return "", nil
	}
	defer func() {
		if r := recover(); r != nil {
			masked, failure = "", &MaskError{PanicType: fmt.Sprintf("%T", r), Stack: string(debug.Stack())}
		}
	}()
	testseam.MaskFailure(s)
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	if set := sensitiveMaskValues.Load(); set != nil {
		s = set.exact.Replace(s)
		// A split value is joined by whitespace or by a written escape
		// (splitValueGap), so either one makes the split patterns worth
		// running.
		if strings.IndexFunc(s, unicode.IsSpace) >= 0 || strings.IndexByte(s, '\\') >= 0 {
			for _, re := range set.split {
				s = re.ReplaceAllString(s, maskReplacement)
			}
		}
	}
	// Text removed by the next five rules can hold the "@" of an address. They
	// leave removedAt behind it, which the address rule reads and takes out.
	s = maskValueKeepingAt(s, maskAuthHeader, 1)
	s = maskValueKeepingAt(s, maskBearer, 1)
	s = maskBasic.ReplaceAllStringFunc(s, maskBasicToken)
	s = maskJSONSecretValues(s)
	s = maskValueKeepingAt(s, maskQuerySecret, 2)
	// After the rules for named values, so that it only ever removes more than
	// they do: the other way round it would take the name of a key, and the rest
	// of the value would stay readable.
	s = maskAddressSignIn(s)
	s = maskKeyShaped.ReplaceAllString(s, maskReplacement)
	s = maskJWT.ReplaceAllString(s, maskReplacement)
	s = maskPrefixed.ReplaceAllString(s, "${1}"+maskReplacement)
	s = maskOpaqueRun.ReplaceAllStringFunc(s, func(run string) string {
		if hasLetterAndDigit(run) {
			return maskReplacement
		}
		return run
	})
	s = strings.ReplaceAll(s, sharedFilterMarker, maskReplacement)
	return s, nil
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
// (maskSecretKeys): in plain JSON, and in JSON quoted inside strings up to
// maxJSONEscapeDepth levels deep ({\"password\":\"…\"}, quoted twice, and so
// on), however each level spells its escapes.
//
// It reads the text level by level. Level 0 is the text itself. Each next
// level decodes the previous one's JSON string escapes (\" \\ \/ \b \f \n \r
// \t and \uXXXX, surrogate pairs included); every character keeps the source
// bytes it was spelled with. A quote that was not escaped one level up ended
// the string holding this level's text, so it becomes a barrier: no scan
// crosses it, and an escape that is plain string data at one level is only
// ever structure at the next. At every level a small tokenizer finds
// "key": value pairs whose key, escapes decoded, is secret-named and marks the
// value's source span: a string's content, a whole array or object (brackets
// inside strings skipped), or a bare literal up to the next delimiter. A value
// that runs into a barrier or the end of the text (it was cut) is marked up to
// there. A value already reading [redacted] is left alone, so masking twice
// changes nothing. Overlapping spans from different levels are merged and
// each is replaced by the marker once; every other byte is kept as it was.
func maskJSONSecretValues(s string) string {
	if !strings.ContainsAny(s, `"\`) {
		return s
	}
	units := jsonLevelZero(s)
	var spans [][2]int
	for level := 0; level <= maxJSONEscapeDepth; level++ {
		spans = append(spans, jsonSecretSpans(units)...)
		next, decoded := jsonDecodeLevel(units)
		if !decoded {
			break
		}
		units = next
	}
	if len(spans) == 0 {
		return s
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i][0] < spans[j][0] })
	var b strings.Builder
	last := 0
	for i := 0; i < len(spans); {
		start, end := spans[i][0], spans[i][1]
		for i++; i < len(spans) && spans[i][0] < end; i++ {
			end = max(end, spans[i][1])
		}
		b.WriteString(s[last:start])
		b.WriteString(replacementFor(s[start:end]))
		last = end
	}
	b.WriteString(s[last:])
	return b.String()
}

// maxJSONEscapeDepth bounds how many quoting levels maskJSONSecretValues
// decodes.
const maxJSONEscapeDepth = 16

// maxJSONKeyRunes bounds the length of a key name read as a candidate, which
// keeps the scan linear in quote-heavy text; every secret key name is shorter.
const maxJSONKeyRunes = 64

// jsonUnit is one character of the text at one JSON quoting level, with the
// source bytes [start, end) that spell it. barrier marks a quote left
// unescaped one level up: the end of the string holding this level's text.
type jsonUnit struct {
	r          rune
	start, end int
	barrier    bool
}

func jsonLevelZero(s string) []jsonUnit {
	units := make([]jsonUnit, 0, len(s))
	for i := 0; i < len(s); {
		r, w := utf8.DecodeRuneInString(s[i:])
		units = append(units, jsonUnit{r: r, start: i, end: i + w})
		i += w
	}
	return units
}

// jsonDecodeLevel returns the next level: escapes decoded, unescaped quotes
// turned into barriers. decoded reports whether any escape was found; with
// none there is no deeper JSON to read.
func jsonDecodeLevel(units []jsonUnit) (next []jsonUnit, decoded bool) {
	next = make([]jsonUnit, 0, len(units))
	for i := 0; i < len(units); i++ {
		u := units[i]
		switch {
		case u.barrier:
		case u.r == '"':
			u.barrier = true
		case u.r == '\\':
			if r, n := jsonEscapeAt(units, i); n > 0 {
				u = jsonUnit{r: r, start: u.start, end: units[i+n-1].end}
				i += n - 1
				decoded = true
			}
		}
		next = append(next, u)
	}
	return next, decoded
}

// jsonEscapeAt decodes the escape whose backslash is units[i], returning the
// character and the number of units it spans (0: not a valid escape, which
// stays plain data).
func jsonEscapeAt(units []jsonUnit, i int) (rune, int) {
	c, ok := jsonDataAt(units, i+1)
	if !ok {
		return 0, 0
	}
	switch c {
	case '"', '\\', '/':
		return c, 2
	case 'b':
		return '\b', 2
	case 'f':
		return '\f', 2
	case 'n':
		return '\n', 2
	case 'r':
		return '\r', 2
	case 't':
		return '\t', 2
	case 'u':
	default:
		return 0, 0
	}
	r, ok := jsonHex4(units, i+2)
	if !ok {
		return 0, 0
	}
	if !utf16.IsSurrogate(r) {
		return r, 6
	}
	if a, okA := jsonDataAt(units, i+6); okA && a == '\\' {
		if b, okB := jsonDataAt(units, i+7); okB && b == 'u' {
			if lo, okLo := jsonHex4(units, i+8); okLo {
				if pair := utf16.DecodeRune(r, lo); pair != unicode.ReplacementChar {
					return pair, 12
				}
			}
		}
	}
	return unicode.ReplacementChar, 6
}

func jsonHex4(units []jsonUnit, i int) (rune, bool) {
	var v rune
	for k := i; k < i+4; k++ {
		c, ok := jsonDataAt(units, k)
		if !ok {
			return 0, false
		}
		switch {
		case c >= '0' && c <= '9':
			v = v<<4 | (c - '0')
		case c >= 'a' && c <= 'f':
			v = v<<4 | (c - 'a' + 10)
		case c >= 'A' && c <= 'F':
			v = v<<4 | (c - 'A' + 10)
		default:
			return 0, false
		}
	}
	return v, true
}

// jsonDataAt returns the character at i unless i is past the end or a
// barrier.
func jsonDataAt(units []jsonUnit, i int) (rune, bool) {
	if i < 0 || i >= len(units) || units[i].barrier {
		return 0, false
	}
	return units[i].r, true
}

func jsonIs(units []jsonUnit, i int, r rune) bool {
	c, ok := jsonDataAt(units, i)
	return ok && c == r
}

// jsonSecretSpans returns the source spans of the secret-named keys' values
// at one level.
func jsonSecretSpans(units []jsonUnit) [][2]int {
	var spans [][2]int
	for i := 0; i < len(units); i++ {
		if !jsonIs(units, i, '"') || jsonEscaped(units, i) {
			continue
		}
		after, ok := jsonSecretKeyAt(units, i)
		if !ok {
			continue
		}
		j := jsonSkipSpace(units, after)
		if !jsonIs(units, j, ':') {
			continue
		}
		a, b := jsonValueSpan(units, jsonSkipSpace(units, j+1))
		if b > a {
			spans = append(spans, [2]int{units[a].start, units[b-1].end})
			i = b - 1
		}
	}
	return spans
}

// jsonEscaped reports whether the character at i is escaped at this level:
// an odd run of backslashes right before it.
func jsonEscaped(units []jsonUnit, i int) bool {
	n := 0
	for k := i - 1; jsonIs(units, k, '\\'); k-- {
		n++
	}
	return n%2 == 1
}

// jsonSecretKeyAt reads the string opening at units[i] as a key: it returns
// the index after its closing quote and whether its name, escapes decoded,
// is secret-named.
func jsonSecretKeyAt(units []jsonUnit, i int) (int, bool) {
	key := make([]rune, 0, 16)
	for j := i + 1; j < len(units) && len(key) <= maxJSONKeyRunes; j++ {
		c, ok := jsonDataAt(units, j)
		switch {
		case !ok:
			return 0, false
		case c == '"':
			return j + 1, maskSecretKeyName.MatchString(string(key))
		case c == '\\':
			r, n := jsonEscapeAt(units, j)
			if n == 0 {
				return 0, false
			}
			key = append(key, r)
			j += n - 1
		default:
			key = append(key, c)
		}
	}
	return 0, false
}

func jsonSkipSpace(units []jsonUnit, i int) int {
	for {
		c, ok := jsonDataAt(units, i)
		if !ok || (c != ' ' && c != '\t' && c != '\r' && c != '\n') {
			return i
		}
		i++
	}
}

// jsonValueSpan returns the unit range [a, b) to mask for the value starting
// at i: a string's content, a whole array or object, or a bare literal. An
// empty range means nothing to mask (no value, or one already masked).
func jsonValueSpan(units []jsonUnit, i int) (a, b int) {
	c, ok := jsonDataAt(units, i)
	switch {
	case !ok:
		return i, i
	case c == '"':
		return i + 1, jsonStringEnd(units, i+1)
	case jsonHasMarker(units, i):
		return i, i
	case c == '[' || c == '{':
		return i, jsonContainerEnd(units, i)
	}
	b = i
	for {
		c, ok := jsonDataAt(units, b)
		if !ok || strings.ContainsRune(" \t\r\n,}]\\\"", c) {
			return i, b
		}
		b++
	}
}

// jsonStringEnd returns the index of the quote closing the string whose
// content starts at i, or of the barrier or end the string runs into.
func jsonStringEnd(units []jsonUnit, i int) int {
	for ; i < len(units); i++ {
		c, ok := jsonDataAt(units, i)
		switch {
		case !ok, c == '"':
			return i
		case c == '\\' && !units[min(i+1, len(units)-1)].barrier:
			i++
		}
	}
	return len(units)
}

// jsonContainerEnd returns the index just past the array or object opening
// at i, counting brackets outside strings only; a container that runs into a
// barrier or the end of the text ends there.
func jsonContainerEnd(units []jsonUnit, i int) int {
	level := 0
	for j := i; j < len(units); j++ {
		c, ok := jsonDataAt(units, j)
		switch {
		case !ok:
			return j
		case c == '"':
			j = jsonStringEnd(units, j+1)
			if !jsonIs(units, j, '"') {
				return j
			}
		case c == '[' || c == '{':
			level++
		case c == ']' || c == '}':
			level--
			if level == 0 {
				return j + 1
			}
		}
	}
	return len(units)
}

// jsonHasMarker reports whether the value at i already reads [redacted].
func jsonHasMarker(units []jsonUnit, i int) bool {
	for k, r := range maskReplacement {
		if !jsonIs(units, i+k, r) {
			return false
		}
	}
	return true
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

// MaskIngressText masks a whole provider answer where it comes in, before
// any message is picked out of it, logged or forwarded (notifications spec
// §15.1 M1–M6, D81, FR-070): a registered value split across two lines is
// masked because both halves reach the masker together. It is
// MaskSecretTextOrFailure; when masking fails the text is dropped ("") and
// one ERROR names what was being masked (source) with the panic type and
// stack, never the text itself.
func MaskIngressText(source, text string) string {
	masked, failure := MaskSecretTextOrFailure(text)
	if failure != nil {
		ErrorCF("mask", "provider text could not be masked and was dropped",
			map[string]any{"source": source, "panic_type": failure.PanicType, "stack": failure.Stack})
		return ""
	}
	return masked
}

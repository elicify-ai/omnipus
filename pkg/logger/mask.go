package logger

import (
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

// maskReplacement is the marker every §15.1 rule writes in place of the text
// it removes (notifications spec §15.1, rules M1–M6).
const maskReplacement = "[redacted]"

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
	// A JSON string value, escapes included (\" does not end it).
	maskJSONSecret = regexp.MustCompile(`(?i)("` + maskSecretKeys + `"\s*:\s*")(?:[^"\\]|\\.)*(")`)
	// The same value inside a JSON text that is itself escaped once, as when
	// a body is quoted inside another string: {\"password\":\"...\"}.
	maskEscapedJSONSecret = regexp.MustCompile(`(?i)(\\"` + maskSecretKeys + `\\"\s*:\s*\\")(?:[^"\\]|\\[^"])*(\\")`)
	maskQuerySecret       = regexp.MustCompile(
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
//	   Basic (maskBasicToken), the values of the named JSON keys — escapes
//	   included, also inside once-escaped JSON — and query keys);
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
	s = maskJSONSecret.ReplaceAllString(s, "${1}"+maskReplacement+"${2}")
	s = maskEscapedJSONSecret.ReplaceAllString(s, "${1}"+maskReplacement+"${2}")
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
// prose. The narrow rule: the word is masked when it contains a digit, "+",
// "/" or "=", or mixes lower case with an upper-case letter after its first
// character (dXNlcjpwYXNz). A lower-case, capitalised or all-capitals word
// ("Basic settings", "Basic Plan", "Basic HTTP") is kept, so ordinary
// sentences are not rewritten. A Basic credential in an Authorization or
// Proxy-Authorization header is masked whole by the header rule before this
// runs; the residual is an all-letters credential written as prose.
func maskBasicToken(match string) string {
	parts := maskBasic.FindStringSubmatch(match)
	if len(parts) != 4 || !basicCredentialShaped(parts[3]) {
		return match
	}
	return parts[1] + parts[2] + maskReplacement
}

func basicCredentialShaped(word string) bool {
	if strings.ContainsAny(word, "0123456789+/=") {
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

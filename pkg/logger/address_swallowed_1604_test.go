package logger

import (
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Notifications spec §15.1 M3 and #1604: discard the entire sign-in part,
// including fragments after an embedded @, while keeping the host and path.
func Test1604AddressSignInIsRemovedAndHostSurvives(t *testing.T) {
	const want = "https://[redacted]@h.example/x"
	for _, tc := range []struct{ name, input string }{
		{"quoted name", `https://"paper":quiet@h.example/x`},
		{"angle brackets", `https://<user>:quiet@h.example/x`},
		{"leading space", `https:// paper:quiet@h.example/x`},
		{"leading tab", "https://\tpaper:quiet@h.example/x"},
		{"embedded at then quote", `https://paper:qui@"etplum@h.example/x`},
		{"embedded at then space", `https://paper:qui@ etplum@h.example/x`},
		{"embedded at then quoted host lookalike", `https://paper@"x.com:quiet@h.example/x`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := maskAddressFixture1604(t, tc.input); got != want {
				t.Errorf("masked address = %q, want %q", got, want)
			}
		})
	}
}

// #1604 permits over-redaction when another authentication carrier overlaps
// the sign-in part. The scheme and any leading prose still have to survive.
func Test1604AddressSignInIsRemovedWithOverlappingCarriers(t *testing.T) {
	const query = `https://paper:qui?token=et@h.example/x`
	for _, tc := range []struct{ name, input, prefix string }{
		{"query token", query, "https://"},
		{"ampersand key", `https://paper:qui&key=et@h.example/x`, "https://"},
		{"slash secret", `https://paper:qui/secret=et@h.example/x`, "https://"},
		{"password starts with key", `https://paper:key=quiet@h.example/x`, "https://"},
		{"bearer", `https://paper:qui bearer etplum@h.example/x`, "https://"},
		{"authorization header", `https://paper:qui authorization: etplum@h.example/x`, "https://"},
		{"leading prose", "cannot open " + query, "cannot open https://"},
		{"leading prose and two addresses", "cannot open " + query + ` or https://maple:hu?token=sh@k.example/y`, "cannot open https://"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := maskAddressFixture1604(t, tc.input)
			if !strings.HasPrefix(got, tc.prefix) {
				t.Errorf("masked text = %q, want prefix %q", got, tc.prefix)
			}
			if !strings.Contains(got, "[redacted]") {
				t.Errorf("masked text = %q, want a redaction marker", got)
			}
			for _, fragment := range []string{"paper", "qui", "et@", "quiet", "etplum", "maple", "hu", "sh@", "hush"} {
				if strings.Contains(got, fragment) {
					t.Errorf("masked text = %q, still contains sign-in fragment %q", got, fragment)
				}
			}
		})
	}
}

func Test1604AddressMaskingDistinguishesSecretsFromPlainText(t *testing.T) {
	const prose = `https://api.example.com/v1 sent to bird@x.example`
	for _, tc := range []struct{ name, input, want string }{
		{"query value includes at", `https://api.example.com/v1?token=quiet@plum`, `https://api.example.com/v1?token=[redacted]`},
		{"email in separate prose", prose, prose},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := maskAddressFixture1604(t, tc.input); got != tc.want {
				t.Errorf("masked text = %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("password value includes at", func(t *testing.T) {
		got := maskAddressFixture1604(t, `//password=quiet@plum`)
		if !strings.Contains(got, "[redacted]") || strings.Contains(got, "quiet") || strings.Contains(got, "plum") {
			t.Errorf("masked text = %q, want a redaction marker and neither half of the password", got)
		}
	})
}

func Test1604AddressMaskingFinishesWithinBudget(t *testing.T) {
	const (
		chunk = "//a:b?token=c@d "
		size  = 200_000
		limit = addressLargeInputMaskBudget1604
	)
	input := strings.Repeat(chunk, size/len(chunk))
	if len(input) != size {
		t.Fatalf("fixture is %d bytes, want %d", len(input), size)
	}
	start := time.Now()
	got, failure := MaskSecretTextOrFailure(input)
	elapsed := time.Since(start)
	if failure != nil {
		t.Fatalf("masking failed on %d bytes: %+v", size, failure)
	}
	if !utf8.ValidString(got) {
		t.Errorf("masking the %d-byte fixture returned invalid UTF-8", size)
	}
	if elapsed > limit {
		t.Errorf("masking %d bytes took %s, want at most %s", size, elapsed, limit)
	}
}

func maskAddressFixture1604(t *testing.T, input string) string {
	t.Helper()
	got, failure := MaskSecretTextOrFailure(input)
	if failure != nil {
		t.Fatalf("masking failed: %+v", failure)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("masking %q returned invalid UTF-8: %q", input, got)
	}
	return got
}

// #1604 v6: existing secret carriers run first. Address masking may cut more
// text, but must not expose any of the marked credential fragments.
func Test1604AddressMaskingV6LeavesNoCredentialFragments(t *testing.T) {
	const (
		registry = `https://registry.example.org/@scope/pkg`
		emailURL = `https://api.example.com:8443/v1?email=bird@x.example`
	)
	for _, tc := range []struct{ name, input, want string }{
		{"JSON password", `{"password":"q//r?key=s@t\"zzTAIL"}`, `{"password":"[redacted]"}`},
		{"JSON API key", `{"api_key":"q//r?key=s@t\"zzTAIL"}`, ""},
		{"JSON token", `{"token":"q//r?key=s@t\"zzTAIL"}`, ""},
		{"JSON inside a string", `{"inner":"{\"password\":\"q//r?key=s@t\\\"zzTAIL\"}"}`, ""},
		{"second secret is bearer", `https://zzq:zzr?token=zza@h.example;bearer zzTOK`, ""},
		{"second secret is authorization header", `GET http://litellm/v1?key=zzme@h.example;Authorization: Token zzTOK`, ""},
		{"hostlike name before semicolon", `//zzjohn.smith;x:zzpw?token=zz@h.example`, ""},
		{"hostlike name before space", `//zzjohn.smith zzz:zzpw?token=zz@h.example`, ""},
		{"hostlike name before quote", `//zzjohn.smith"zzz:zzpw?token=zz@h.example`, ""},
		{"hostlike name before bearer", `//zzjohn.smith zzz:zzpw bearer zzx@h.example`, ""},
		{"address and JSON password", `//zzname:zzpw{"password":"zz@h.example"}`, ""},
		{"one slash", `https:/zzname:zzpw@h.example/x`, ""},
		{"backslashes", `https:\\zzname:zzpw@h.example/x`, ""},
		{"written Unicode slash escapes", `https:\u002f\u002fzzname:zzpw@h.example/x`, ""},
		{"percent-encoded slashes", `https:%2F%2Fzzname:zzpw@h.example/x`, ""},
		{"registry scope is not sign-in", registry, registry},
		{"ordinary email query value is not sign-in", emailURL, emailURL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := maskAddressFixture1604(t, tc.input)
			assertNoAddressMarker1604(t, tc.input, got)
			if tc.want != "" && got != tc.want {
				t.Errorf("masked text = %q, want %q", got, tc.want)
			}
		})
	}

	t.Run("second secret is a Basic pair", func(t *testing.T) {
		// These two blocks are the base64 encoding of the dummy pair zzname:zzpw.
		const basicStart, basicEnd = "enpuYW1l", "Onp6cHc"
		const input = `GET http://litellm/v1?key=zzme@h.example;Basic ` + basicStart + basicEnd + "="
		got := maskAddressFixture1604(t, input)
		assertNoAddressMarker1604(t, input, got)
		for _, fragment := range []string{basicStart, basicEnd} {
			if strings.Contains(got, fragment) {
				t.Errorf("masked text = %q, retains encoded Basic credential fragment %q", got, fragment)
			}
		}
	})

	t.Run("replacement character beside address survives", func(t *testing.T) {
		const input = "text \uFFFDhttps://zzname:zzpw@h.example/x"
		got := maskAddressFixture1604(t, input)
		assertNoAddressMarker1604(t, input, got)
		if !strings.ContainsRune(got, '\uFFFD') {
			t.Errorf("masked text = %q, want the original U+FFFD to survive", got)
		}
	})
}

// Keep a real named query assignment in every generated input. Only its
// value contains zz; the surrounding fragments are varied independently.
func Test1604AddressMaskingV6NamedQueryValueNeverSurvives(t *testing.T) {
	const seed, samples, budget = 160406, 2_000, addressNamedQueryMaskBudget1604
	rng := rand.New(rand.NewPCG(seed, seed))
	draw := func(parts []string) string { return parts[rng.IntN(len(parts))] }
	prefixes := []string{"", "GET ", "Bearer example ", "Authorization: Token example; ", `"quoted" `, `{"token":"example"} `}
	slashes := []string{"//", "https://", "https:/", `https:\\`, `https:\u002f\u002f`, "https:%2F%2F"}
	paths := []string{"h.example/v1", "name:value@h.example/x", "john.smith;x:value@h.example", "john.smith user:value@h.example", "h.example/@scope/pkg"}
	separators := []string{"?", "?mode=plain&"}
	keys := []string{"token", "key", "password", "api_key", "access_token", "refresh_token", "secret"}
	valueTails := []string{"", "@h.example", "@zzend.example"}
	suffixes := []string{"", ";", " tail", `"quoted tail"`, "&view=summary", ";Bearer example", ";Authorization: Token example", ` {"password":"example"}`, ` \u0022 tail`}
	wrappers := []struct{ open, close string }{{"", ""}, {`"`, `"`}, {`{"message":"`, `"}`}, {`{"password":"`, `"}`}}

	start := time.Now()
	for i := 0; i < samples; i++ {
		wrap := wrappers[rng.IntN(len(wrappers))]
		payload := "value" + strconv.Itoa(i)
		value := "zz" + payload + draw(valueTails)
		input := draw(prefixes) + wrap.open + draw(slashes) + draw(paths) +
			draw(separators) + draw(keys) + "=" + value + wrap.close + draw(suffixes)
		got := maskAddressFixture1604(t, input)
		if strings.Contains(got, "zz") || strings.Contains(got, payload) {
			t.Fatalf("seed %d, sample %d: masked %q to %q, retaining part of query value %q", seed, i, input, got, value)
		}
	}
	if elapsed := time.Since(start); elapsed >= budget {
		t.Errorf("%d seeded masking cases took %s, want under %s", samples, elapsed, budget)
	}
}

func assertNoAddressMarker1604(t *testing.T, input, got string) {
	t.Helper()
	if strings.Contains(got, "zz") {
		t.Errorf("masked %q to %q, retaining a credential fragment marked by zz", input, got)
	}
}

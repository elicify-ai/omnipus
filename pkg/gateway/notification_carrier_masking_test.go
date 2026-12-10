// notification_carrier_masking_test.go — brief-17 RED for security finding
// S3 (security-lead round-1 F3; round-2 residuals S3-C, S3-D, S3-E; round-3
// residuals R3-1 escaped JSON whitespace, R3-2 printable non-ASCII Basic
// credentials, R3-3 non-idempotent bare-value replacement):
// authentication-carrier masking leaves identifiable secrets visible.
//
// Oracle (notifications spec, frozen at 8c23aef87):
//   - §15.1 M3: authentication carriers — `Bearer <token>`, `Basic <token>`,
//     and the values of JSON or query keys named `password` (among others) —
//     have their value replaced with `[redacted]`. The closure requirement:
//     apply M3 to the COMPLETE carrier value, including escaped JSON
//     strings, without silently exempting short or alphabetic tokens.
//   - D82 does NOT cover these: the explicit carrier identifies the value as
//     a secret, whatever its length or alphabet.
//   - DS-SEC rows 4, 9, 10, 13: row 13 (`…a1b2c3`) is the documented limit —
//     output equals input — and doubles here as the false-positive control;
//     rows 4/9's carrier masking is the asserted behaviour.
//   - Fragment oracle (DS-SEC row 15's strength): no substring of 4 or more
//     characters of the secret value survives — not just absence of the
//     full token — in title or body, on the persisted entry and on the
//     delivered frame.
//
// Every value is UNREGISTERED: only the carrier rules may recognise it. Each
// fixture rides the real task producer (§8.1) through the real store Notify
// masking pass and the real frame delivery, with the value in both the
// title and the body.
package gateway

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/notifications"
)

// s3RunSuffix is the harness's own body suffix: s3Emit always emits
// Cause = text + s3RunSuffix. Idempotence comparisons must account for it —
// feeding a stored body back through the emitter appends the suffix a second
// time by construction, which is a harness artifact, not a masking property
// (test-side fix C).
const s3RunSuffix = " — run aborted"

// s3Fixture is one real producer stack with NOTHING registered: every
// recognisable secret must be caught by its carrier (M3) alone.
type s3Fixture struct {
	cfg    *config.Config
	al     *agent.AgentLoop
	store  *notifications.Store
	frames chan []byte
	hook   agent.TaskNotificationFunc
	seq    int
}

func s3NewFixture(t *testing.T) *s3Fixture {
	t.Helper()
	// Defensive: this test's oracles require an EMPTY registered-value set —
	// a leak from a sibling test in the same binary would invalidate them.
	logger.SetSensitiveMaskValues(nil)
	logger.SetSensitiveValueReplacer(nil)
	t.Cleanup(func() {
		logger.SetSensitiveMaskValues(nil)
		logger.SetSensitiveValueReplacer(nil)
	})
	cfg := producersConfig()
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, cfg, msgBus, producersIdleProvider{})
	store := notifications.NewStore(t.TempDir())
	producersEnable(t, store, "dana", "task_failed")
	producersEnable(t, store, "bob", "task_failed")
	wc, frames := makeForwarderTestConn(256)
	wc.userID = "dana"
	h := newWSHandler(msgBus, al, "")
	al.SetEventSyncTap(func(event agent.Event) { forwardStopTestEvent(h, wc, event) })
	return &s3Fixture{
		cfg:    cfg,
		al:     al,
		store:  store,
		frames: frames,
		hook:   taskNotifier(store, al, func() *config.Config { return cfg }),
	}
}

// s3Emit drives the real task producer with the text in both the title and
// the body and returns the stored entry.
func (f *s3Fixture) s3Emit(t *testing.T, taskID, text string) notifications.Notification {
	t.Helper()
	f.seq++
	f.hook(agent.TaskNotificationEvent{
		Kind:        generated.NotificationKindTaskFailed,
		TaskID:      taskID,
		TaskTitle:   text,
		WorkspaceID: "ws-s3",
		Cause:       text + s3RunSuffix,
		AgentID:     "mia",
	})
	var found notifications.Notification
	require.Eventually(t, func() bool {
		for _, e := range producersEntryFor(t, f.store, "dana") {
			if e.Type == notifications.TypeTaskFailed && e.CoalesceKey == "task:"+taskID {
				found = e
				return true
			}
		}
		return false
	}, 5*time.Second, 10*time.Millisecond, "the producer stored the centre entry")
	return found
}

// s3FrameFor drains the connection until the entry's created frame arrives.
func s3FrameFor(t *testing.T, f *s3Fixture, entryID string) generated.NotificationCreatedFrame {
	t.Helper()
	var found *generated.NotificationCreatedFrame
	require.Eventually(t, func() bool {
		for {
			select {
			case raw := <-f.frames:
				var head struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(raw, &head) != nil {
					continue
				}
				if head.Type != string(generated.WsFrameTypeNotificationCreated) {
					continue
				}
				var fr generated.NotificationCreatedFrame
				if json.Unmarshal(raw, &fr) != nil {
					continue
				}
				if fr.Notification.Id == entryID {
					found = &fr
					return true
				}
				continue
			default:
			}
			return false
		}
	}, 5*time.Second, 10*time.Millisecond,
		"§8.2 step 7: the entry's created frame reaches the recipient's connection")
	return *found
}

// s3AssertNoCarrierFragments runs the fragment oracle alone: no window of
// four or more characters of the value survives in title or body.
func s3AssertNoCarrierFragments(t *testing.T, title, body, secret, where string) {
	t.Helper()
	for _, w := range s2SecretWindows(secret) {
		require.NotContains(t, title, w,
			"%s title: a fragment of the carrier value survives (window %q) — §15.1 M3 must mask the COMPLETE carrier value (S3/F3)", where, w)
		require.NotContains(t, body, w,
			"%s body: a fragment of the carrier value survives (window %q) — §15.1 M3 must mask the COMPLETE carrier value (S3/F3)", where, w)
	}
}

// s3AssertMasked runs the fragment oracle on one carrier's title and body:
// no window of four or more characters of the value survives, and the
// `[redacted]` replacement is present.
func s3AssertMasked(t *testing.T, title, body, secret, where string) {
	t.Helper()
	s3AssertNoCarrierFragments(t, title, body, secret, where)
	require.Contains(t, body, "[redacted]",
		"%s body: the carrier value's replacement is present", where)
}

// s3NeighbourCompact marshals the neighbour-only document with the same
// encoder the fixtures use and returns the field text without the braces —
// the neighbour expectation is derived from the encoder's own output, never
// hand-written (test-side fix B's rule).
func s3NeighbourCompact(t *testing.T) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"model": "m"})
	require.NoError(t, err, "the encoder builds the neighbour expectation")
	s := string(b)
	require.True(t, len(s) >= 2 && s[0] == '{' && s[len(s)-1] == '}',
		"the neighbour document is one JSON object")
	return s[1 : len(s)-1]
}

// s3jsonEscape applies JSON string escaping to s, times times, and returns
// the escaped text WITHOUT the outer quotes — the textual form the value
// takes at that nesting depth.
func s3jsonEscape(t *testing.T, s string, times int) string {
	t.Helper()
	v := s
	for i := 0; i < times; i++ {
		b, err := json.Marshal(v)
		require.NoError(t, err)
		v = string(b[1 : len(b)-1])
	}
	return v
}

func TestUnregisteredCarrierSecretsMasked_S3(t *testing.T) {
	t.Run("bearer_alphabetic_token", func(t *testing.T) {
		// The token has no digit or punctuation — it is still a Bearer
		// carrier value (§15.1 M3; round-1 F3 row 1).
		f := s3NewFixture(t)
		entry := f.s3Emit(t, "task-s3-bearera", "Bearer ABCDEFGHIJKL rejected")
		s3AssertMasked(t, entry.Title, entry.Body, "ABCDEFGHIJKL", "persisted")
		frame := s3FrameFor(t, f, entry.ID)
		s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, "ABCDEFGHIJKL", "delivered")
	})

	t.Run("bearer_short_token", func(t *testing.T) {
		// Six characters — below any length heuristic — but the carrier
		// names it (round-1 F3 row 2).
		f := s3NewFixture(t)
		entry := f.s3Emit(t, "task-s3-bearers", "Bearer a1b2c3 rejected")
		s3AssertMasked(t, entry.Title, entry.Body, "a1b2c3", "persisted")
		frame := s3FrameFor(t, f, entry.ID)
		s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, "a1b2c3", "delivered")
	})

	t.Run("json_escaped_quote_raw", func(t *testing.T) {
		// The once-escaped raw form: the JSON string value ends at an
		// escaped quote, so a matcher that stops there leaves the rest of
		// the secret visible (round-1 F3 row 3).
		f := s3NewFixture(t)
		entry := f.s3Emit(t, "task-s3-jsonraw", `{"password":"xx\"Seven9!"}`)
		s3AssertMasked(t, entry.Title, entry.Body, `xx"Seven9!`, "persisted")
		frame := s3FrameFor(t, f, entry.ID)
		s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, `xx"Seven9!`, "delivered")
	})

	// The encoder-generated escaping ladder (round-2 S3-C): the same secret
	// — containing a quote AND a backslash — as plain JSON, once-escaped and
	// twice-escaped text, with the neighbouring non-secret field asserted
	// intact at every depth.
	for _, level := range []struct {
		name  string
		depth int
	}{{"plain", 0}, {"once_escaped", 1}, {"twice_escaped", 2}} {
		t.Run("json_encoder_"+level.name, func(t *testing.T) {
			f := s3NewFixture(t)
			plain, err := json.Marshal(map[string]any{
				"password": `q"Seven\9!`,
				"model":    "m",
			})
			require.NoError(t, err, "the JSON encoder builds the fixture")
			text := string(plain)
			for i := 0; i < level.depth; i++ {
				b, merr := json.Marshal(text)
				require.NoError(t, merr)
				text = string(b[1 : len(b)-1])
			}
			entry := f.s3Emit(t, "task-s3-jsonenc"+level.name, text)
			s3AssertMasked(t, entry.Title, entry.Body, `q"Seven\9!`, "persisted "+level.name)
			// The neighbouring non-secret field must survive intact in its
			// escaping depth's own textual form (round-2 "neighboring
			// non-secret fields remain intact").
			require.Contains(t, entry.Body, s3jsonEscape(t, `"model":"m"`, level.depth),
				"the neighbouring non-secret field survives masking unchanged at this depth")
			frame := s3FrameFor(t, f, entry.ID)
			s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, `q"Seven\9!`, "delivered "+level.name)
			require.Contains(t, *frame.Notification.Body, s3jsonEscape(t, `"model":"m"`, level.depth),
				"the delivered frame keeps the neighbouring field intact at this depth")
		})
	}

	t.Run("json_numeric_value", func(t *testing.T) {
		// A secret-named field with a numeric value — the carrier, not the
		// string-ness, is what identifies it (round-2 S3-D).
		f := s3NewFixture(t)
		entry := f.s3Emit(t, "task-s3-jsonnum", `{"password":12345} rejected`)
		s3AssertMasked(t, entry.Title, entry.Body, "12345", "persisted")
		frame := s3FrameFor(t, f, entry.ID)
		s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, "12345", "delivered")
	})

	t.Run("basic_lowercase_standalone", func(t *testing.T) {
		// `ajoq` is valid Base64 for the complete username/password pair
		// `j:*` — all-lowercase, no digit or punctuation (round-2 S3-E).
		f := s3NewFixture(t)
		entry := f.s3Emit(t, "task-s3-basic1", "Basic ajoq rejected")
		s3AssertMasked(t, entry.Title, entry.Body, "ajoq", "persisted")
		frame := s3FrameFor(t, f, entry.ID)
		s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, "ajoq", "delivered")
	})

	t.Run("basic_lowercase_in_authorization_header", func(t *testing.T) {
		// The same credential inside its full carrier line; the header rule
		// and the standalone echo must behave alike (round-2 "cover
		// standalone echoes and Authorization headers separately").
		f := s3NewFixture(t)
		entry := f.s3Emit(t, "task-s3-basic2", "Authorization: Basic ajoq malformed")
		s3AssertMasked(t, entry.Title, entry.Body, "ajoq", "persisted")
		frame := s3FrameFor(t, f, entry.ID)
		s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, "ajoq", "delivered")
	})

	t.Run("ordinary_text_controls_unchanged", func(t *testing.T) {
		// False-positive controls: ordinary text that merely looks adjacent
		// to a carrier must pass through byte-for-byte, and the documented
		// D82 limit (DS-SEC row 13) must stay exactly as documented — output
		// equals input — so any change to the limit stays visible.
		for _, ctrl := range []struct {
			taskID, text string
		}{
			{"task-s3-ctl1", "Basic settings applied"},
			{"task-s3-ctl2", "Basic Plan upgraded"},
			{"task-s3-ctl3", "Basic HTTP failed"},
			{"task-s3-ctl4", "…a1b2c3"},
			{"task-s3-ctl5", `{"model":"m"}`},
		} {
			f := s3NewFixture(t)
			entry := f.s3Emit(t, ctrl.taskID, ctrl.text)
			require.Contains(t, entry.Body, ctrl.text,
				"the ordinary-text control passes through masking unchanged")
			require.NotContains(t, entry.Body, "[redacted]",
				"the control contains no masking replacement")
		}
	})
}

// TestUnregisteredCarrierMaskingRound3_S3 — the security-lead round-3
// residuals (R3-1, R3-2, R3-3): escaped JSON whitespace defeats the scanner,
// printable non-ASCII Basic credentials are rejected by the decoder, and
// repeated masking must be idempotent for a bare-value replacement.
func TestUnregisteredCarrierMaskingRound3_S3(t *testing.T) {
	t.Run("escaped_json_whitespace_skips_nothing", func(t *testing.T) {
		// R3-1: the scanner consumes physical whitespace only — a real
		// encoder's ESCAPED whitespace (literal backslash-letter tokens)
		// between the colon and the value, or between the key and the
		// colon, must leave the value just as recognisable (§15.1 M3: the
		// carrier names the value; the whitespace encoding around it does
		// not unname it). Every fixture is built with the real JSON
		// encoder and escaped with it, at both the once- and twice-escaped
		// depths, for a string value and a number.
		whitespaceVariants := []struct {
			name string
			ws   string // physical whitespace written into the inner JSON text
		}{
			{"newline", "\n"},
			{"tab", "\t"},
			{"carriage_return", "\r"},
		}
		valueVariants := []struct {
			name   string
			value  string // the raw JSON value token, quotes included for strings
			secret string
		}{
			{"string_value", `"Seven9!"`, "Seven9!"},
			{"number_value", `12345`, "12345"},
		}
		type fixture struct {
			name, text, secret, neighbour string
		}
		fixtures := make([]fixture, 0, (2*len(valueVariants)*len(whitespaceVariants)+len(valueVariants))*2)
		for _, depth := range []struct {
			name  string
			depth int
		}{{"once_escaped", 1}, {"twice_escaped", 2}} {
			for _, wsv := range whitespaceVariants {
				for _, val := range valueVariants {
					inner := `{"password":` + wsv.ws + val.value + `,"model":"m"}`
					fixtures = append(fixtures, fixture{
						name:      "colon_to_value_" + wsv.name + "_" + val.name + "_" + depth.name,
						text:      s3jsonEscape(t, inner, depth.depth),
						secret:    val.secret,
						neighbour: s3jsonEscape(t, `"model":"m"`, depth.depth),
					})
					inner = `{"password"` + wsv.ws + `:` + val.value + `,"model":"m"}`
					fixtures = append(fixtures, fixture{
						name:      "key_to_colon_" + wsv.name + "_" + val.name + "_" + depth.name,
						text:      s3jsonEscape(t, inner, depth.depth),
						secret:    val.secret,
						neighbour: s3jsonEscape(t, `"model":"m"`, depth.depth),
					})
				}
			}
			// json.MarshalIndent bases: real indented JSON full of physical
			// whitespace around every token, then encoder-escaped. The
			// neighbour expectation derives from the SAME encoder output as
			// the fixture (test-side fix B): MarshalIndent writes
			// `"model": "m"` — with a space after the colon — so the
			// expected neighbour is the model line of a MarshalIndent render
			// of the neighbour alone, never the hand-written compact form.
			for _, val := range valueVariants {
				var inner string
				if val.name == "string_value" {
					b, err := json.MarshalIndent(map[string]any{"password": "Seven9!", "model": "m"}, "", " ")
					require.NoError(t, err, "the encoder builds the indented fixture")
					inner = string(b)
				} else {
					b, err := json.MarshalIndent(map[string]any{"password": 12345, "model": "m"}, "", " ")
					require.NoError(t, err, "the encoder builds the indented fixture")
					inner = string(b)
				}
				nb, nerr := json.MarshalIndent(map[string]any{"model": "m"}, "", " ")
				require.NoError(t, nerr, "the encoder builds the neighbour expectation")
				var neighbourPhysical string
				for _, line := range strings.Split(string(nb), "\n") {
					if strings.Contains(line, `"model"`) {
						neighbourPhysical = strings.TrimSpace(line)
						break
					}
				}
				require.NotEmpty(t, neighbourPhysical,
					"the encoder's neighbour render contains the model field")
				fixtures = append(fixtures, fixture{
					name:      "marshal_indent_" + val.name + "_" + depth.name,
					text:      s3jsonEscape(t, inner, depth.depth),
					secret:    val.secret,
					neighbour: s3jsonEscape(t, neighbourPhysical, depth.depth),
				})
			}
		}
		for _, fx := range fixtures {
			t.Run(fx.name, func(t *testing.T) {
				f := s3NewFixture(t)
				entry := f.s3Emit(t, "task-s3-r3-"+fx.name, fx.text)
				s3AssertMasked(t, entry.Title, entry.Body, fx.secret, "persisted "+fx.name)
				require.Contains(t, entry.Body, fx.neighbour,
					"the neighbouring non-secret field survives unchanged at this depth")
				frame := s3FrameFor(t, f, entry.ID)
				s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, fx.secret, "delivered "+fx.name)
				require.Contains(t, *frame.Notification.Body, fx.neighbour,
					"the delivered frame keeps the neighbouring field intact")
			})
		}
	})

	t.Run("basic_printable_utf8_credential", func(t *testing.T) {
		// R3-2: `ajoqwqoq` is Base64 for `j:*ª*` — username and password
		// separated by the required colon, printable UTF-8 (RFC 7617 §2.1).
		// The carrier names it; no alphabet or byte-value rule may exempt
		// it. Standalone echo and Authorization header, separately.
		for _, variant := range []struct {
			name, text string
		}{
			{"standalone", "Basic ajoqwqoq rejected"},
			{"authorization_header", "Authorization: Basic ajoqwqoq malformed"},
		} {
			t.Run(variant.name, func(t *testing.T) {
				f := s3NewFixture(t)
				entry := f.s3Emit(t, "task-s3-r3basic-"+variant.name, variant.text)
				s3AssertMasked(t, entry.Title, entry.Body, "ajoqwqoq", "persisted "+variant.name)
				frame := s3FrameFor(t, f, entry.ID)
				s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, "ajoqwqoq", "delivered "+variant.name)
			})
		}
	})

	t.Run("repeated_masking_is_idempotent_for_bare_value", func(t *testing.T) {
		// R3-3: masking the same text twice — the producer pass and the
		// router pass of the real path — must not grow the bare-value
		// replacement: no second closing bracket after `[redacted]`. The
		// second emission feeds the FIRST pass's stored output back through
		// the real producer, so the two passes are the real ones. The
		// emitter appends s3RunSuffix to every body input (test-side fix C),
		// so the second body carries the suffix twice by construction; the
		// comparison below therefore expects the stored body followed by
		// exactly one occurrence of the suffix — the MASKED part must be
		// byte-identical, with nothing grown between the passes.
		f := s3NewFixture(t)
		entry := f.s3Emit(t, "task-s3-r3-idem", `{"password":12345,"model":"m"}`)
		s3AssertMasked(t, entry.Title, entry.Body, "12345", "first pass")
		require.Contains(t, entry.Body, s3jsonEscape(t, `"model":"m"`, 0),
			"the neighbouring non-secret field survives the first pass")

		again := f.s3Emit(t, "task-s3-r3-idem-2", entry.Body)
		require.Equal(t, entry.Body+s3RunSuffix, again.Body,
			"§15.1: masking the already-masked text changes nothing — the second pass's body is the stored body plus only this emission's own suffix (no extra closing bracket after [redacted])")
		require.NotContains(t, again.Body, "]]",
			"R3-3: the bare-value replacement does not grow a closing bracket on the second pass")
		require.Contains(t, again.Body, s3jsonEscape(t, `"model":"m"`, 0),
			"the neighbouring non-secret field survives the second pass")
	})
}

// TestUnregisteredCarrierContainerValuesMasked_S3_R4 — security-lead round 4,
// S3-R4-1 (REPORT-sec-r4.md): the bare-value scanner consumed the container's
// opening bracket, stopped at the first quote and returned success, so a
// secret-named field whose value is an ARRAY or an OBJECT saved and delivered
// the credential intact — `{"password":[redacted]"Seven9!"],"model":"m"}`.
// §15.1 M3 masks the VALUES of the listed keys; it exempts neither arrays nor
// objects (DS-SEC row 9 is a string-valued example, not a whitelist), and
// D82/row 13 does not apply: the `password`/`token` key supplies the
// recognisable secret context.
//
// Per the r4 recommendation every value stays UNREGISTERED (registering the
// fixture would let M1 conceal the M3 defect), the values are short, the
// neighbour expectation derives from the same encoder output as the fixture,
// and each well-formed shape asserts removal on BOTH carriers — the saved
// entry and the delivered frame — with repeat-mask stability on the array and
// object shapes. Red on 8c23aef87 for the reported reason: the container
// value survives behind the inserted marker, and the fragment oracle fires.
func TestUnregisteredCarrierContainerValuesMasked_S3_R4(t *testing.T) {
	secret := "Seven9!" // 7 chars, unregistered — only M3 may recognise it
	arrayDoc, err := json.Marshal(map[string]any{"password": []any{secret}, "model": "m"})
	require.NoError(t, err, "the encoder builds the array fixture")
	objectDoc, err := json.Marshal(map[string]any{"token": map[string]any{"v": secret}, "model": "m"})
	require.NoError(t, err, "the encoder builds the object fixture")
	nestedDoc, err := json.Marshal(map[string]any{"password": map[string]any{"a": []any{secret}}, "model": "m"})
	require.NoError(t, err, "the encoder builds the nested fixture")
	arrayObjDoc, err := json.Marshal(map[string]any{"password": []any{map[string]any{"v": secret}}, "model": "m"})
	require.NoError(t, err, "the encoder builds the array-of-objects fixture")
	neighbour := s3NeighbourCompact(t)

	// assertBoth runs the full removal oracle on the saved entry and the
	// delivered frame (r4: "removal from both the saved entry and delivered
	// frame"), with the neighbour field intact on both.
	assertBoth := func(t *testing.T, f *s3Fixture, entry notifications.Notification, where string) {
		t.Helper()
		s3AssertMasked(t, entry.Title, entry.Body, secret, "persisted "+where)
		require.Contains(t, entry.Body, neighbour,
			"%s: the neighbouring non-secret field survives unchanged (r4)", where)
		frame := s3FrameFor(t, f, entry.ID)
		s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, secret, "delivered "+where)
		require.Contains(t, *frame.Notification.Body, neighbour,
			"%s: the delivered frame keeps the neighbouring field intact (r4)", where)
	}

	t.Run("array_value_masked_with_repeat_stability", func(t *testing.T) {
		// The r4 report's own fixture shape: {"password":["Seven9!"],…}.
		f := s3NewFixture(t)
		entry := f.s3Emit(t, "task-s3-r4-array", string(arrayDoc))
		assertBoth(t, f, entry, "array")
		// Repeat-mask stability (r4): the second real pass over the stored
		// body changes the masked part by nothing — the only difference is
		// the emitter's own suffix (fix C's discipline).
		again := f.s3Emit(t, "task-s3-r4-array-2", entry.Body)
		require.Equal(t, entry.Body+s3RunSuffix, again.Body,
			"r4: repeat masking of the masked container text is stable — only the emitter's own suffix is appended")
		s3AssertNoCarrierFragments(t, again.Title, again.Body, secret, "repeat-masked array")
	})

	t.Run("object_value_masked_with_repeat_stability", func(t *testing.T) {
		// The r4 report's second fixture shape: {"token":{"v":"Seven9!"},…}.
		f := s3NewFixture(t)
		entry := f.s3Emit(t, "task-s3-r4-object", string(objectDoc))
		assertBoth(t, f, entry, "object")
		again := f.s3Emit(t, "task-s3-r4-object-2", entry.Body)
		require.Equal(t, entry.Body+s3RunSuffix, again.Body,
			"r4: repeat masking of the masked container text is stable — only the emitter's own suffix is appended")
		s3AssertNoCarrierFragments(t, again.Title, again.Body, secret, "repeat-masked object")
	})

	t.Run("nested_container_value_masked", func(t *testing.T) {
		// Object → array → string: nesting the value deeper must not move it
		// out of M3's reach.
		f := s3NewFixture(t)
		entry := f.s3Emit(t, "task-s3-r4-nested", string(nestedDoc))
		assertBoth(t, f, entry, "nested")
	})

	t.Run("array_of_objects_value_masked", func(t *testing.T) {
		f := s3NewFixture(t)
		entry := f.s3Emit(t, "task-s3-r4-arrobj", string(arrayObjDoc))
		assertBoth(t, f, entry, "array-of-objects")
	})

	t.Run("escaped_containers_depth_1_and_2", func(t *testing.T) {
		// The container shapes at the encoder's escaping depths (r4:
		// "including nested containers and escaped representations").
		for _, depth := range []struct {
			name  string
			depth int
		}{{"once_escaped", 1}, {"twice_escaped", 2}} {
			for _, doc := range []struct {
				name string
				text string
			}{{"array", string(arrayDoc)}, {"object", string(objectDoc)}} {
				t.Run(doc.name+"_"+depth.name, func(t *testing.T) {
					f := s3NewFixture(t)
					text := s3jsonEscape(t, doc.text, depth.depth)
					entry := f.s3Emit(t, "task-s3-r4-esc-"+doc.name+depth.name, text)
					where := "escaped " + doc.name + " " + depth.name
					s3AssertMasked(t, entry.Title, entry.Body, secret, "persisted "+where)
					require.Contains(t, entry.Body, s3jsonEscape(t, neighbour, depth.depth),
						"%s: the neighbouring non-secret field survives at this depth (r4)", where)
					frame := s3FrameFor(t, f, entry.ID)
					s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, secret, "delivered "+where)
					require.Contains(t, *frame.Notification.Body, s3jsonEscape(t, neighbour, depth.depth),
						"%s: the delivered frame keeps the neighbour intact at this depth (r4)", where)
				})
			}
		}
	})

	t.Run("brackets_inside_strings_leave_neighbours_intact", func(t *testing.T) {
		// A bracketed non-secret string next to the carrier must pass through
		// byte-for-byte, and a bracket inside the secret's own string value
		// must not stop the masking.
		f := s3NewFixture(t)
		bracketsDoc, err := json.Marshal(map[string]any{"note": "[ok] fine", "password": secret + " ]", "model": "m"})
		require.NoError(t, err, "the encoder builds the brackets fixture")
		entry := f.s3Emit(t, "task-s3-r4-brackets", string(bracketsDoc))
		s3AssertMasked(t, entry.Title, entry.Body, secret+" ]", "persisted brackets")
		require.Contains(t, entry.Body, `"note":"[ok] fine"`,
			"r4: the bracketed non-secret neighbour string survives masking byte-for-byte")
		require.Contains(t, entry.Body, neighbour,
			"r4: the neighbouring non-secret field survives unchanged")
		frame := s3FrameFor(t, f, entry.ID)
		s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, secret+" ]", "delivered brackets")
	})

	t.Run("cut_off_container_still_masks_value", func(t *testing.T) {
		// Notification bodies are text: persistence does not reject a
		// container that never closes (r4), and the masker must not rely on
		// well-formedness to remove the value. Per the r4 recommendation the
		// assertions here are complete secret removal and the unchanged
		// neighbour — the marker's shape on an unparseable fragment is the
		// fix's choice, not the spec's.
		for _, cut := range []struct {
			name string
			drop int // trailing bytes removed: the text ends inside the container
		}{
			{"array_unclosed", 2},   // …["Seven9!"   (array never closed)
			{"array_mid_string", 4}, // …["Seven9    (ends inside the value token)
			{"object_unclosed", 2},  // …{"v":"Seven9!"
		} {
			t.Run(cut.name, func(t *testing.T) {
				base := string(arrayDoc)
				if cut.name == "object_unclosed" {
					base = string(objectDoc)
				}
				require.True(t, len(base) > cut.drop, "fixture: the document is longer than the cut")
				text := base[:len(base)-cut.drop]
				f := s3NewFixture(t)
				entry := f.s3Emit(t, "task-s3-r4-cut-"+cut.name, text)
				where := "cut-off " + cut.name
				s3AssertNoCarrierFragments(t, entry.Title, entry.Body, secret, "persisted "+where)
				require.Contains(t, entry.Body, neighbour,
					"%s: the neighbouring non-secret field survives unchanged (r4)", where)
				frame := s3FrameFor(t, f, entry.ID)
				s3AssertNoCarrierFragments(t, frame.Notification.Title, *frame.Notification.Body, secret, "delivered "+where)
			})
		}
	})
}

// TestUnregisteredCarrierUnicodeEscapeSpellings_S3_R5 — security-lead round
// 5, S3-R5-1 (REPORT-sec-r5.md): legal JSON escape spellings defeat quote
// tracking. jsonContainerEnd changes string state only on a literal `"` with
// the expected preceding backslashes and does not recognise `"` as the
// string delimiter, so a `]` (or `[`) inside the password string closes — or
// over-opens — the scanner's container; and jsonValueSpan treats the quote
// after a `\`-spelled backslash as the closing delimiter. Both leave
// the credential visible, and the existing-marker check preserves the leak
// on the next pass.
//
// The fixtures are the report's counterexamples verbatim, valid JSON at both
// layers (verified by the reviewer with an independent decoder); the closure
// requirement is equivalent quote/backslash handling across string and
// container scanning, NOT a global Unicode-escape replacement (string data
// at depth 0 must not become a delimiter). Every value stays UNREGISTERED
// and short: only M3 may recognise it. Red on 8c23aef87 for the reported
// reason: the credential survives on the entry and the frame.
func TestUnregisteredCarrierUnicodeEscapeSpellings_S3_R5(t *testing.T) {
	// The neighbour's textual form at this escaping depth, derived from the
	// same encoder as the fixtures (fix B's rule): at depth 1 the compact
	// neighbour field is written as backslash-escaped quotes.
	neighbourDepth1 := s3jsonEscape(t, `"model":"m"`, 1)
	neighbourDepth2 := s3jsonEscape(t, `"model":"m"`, 2)

	// The report's counterexample 1, verbatim: the element quotes are
	// spelled \u0022 and the password value's DATA begins with `]`, which
	// closes the scanner's container early. After the fix the credential
	// must be gone, the marker present, the neighbour intact, and a second
	// real pass stable (the report: the existing-marker check preserved the
	// leaked suffix on the next pass).
	closeBracket := `{\"password\":[\u0022]Seven9!\u0022],\"model\":\"m\"}`
	t.Run("close_bracket_data_masked_with_repeat_stability", func(t *testing.T) {
		f := s3NewFixture(t)
		entry := f.s3Emit(t, "task-s3-r5-closebracket", closeBracket)
		s3AssertMasked(t, entry.Title, entry.Body, "]Seven9!", "persisted close-bracket")
		require.Contains(t, entry.Body, neighbourDepth1,
			"r5: the neighbouring non-secret field survives unchanged")
		frame := s3FrameFor(t, f, entry.ID)
		s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, "]Seven9!", "delivered close-bracket")
		require.Contains(t, *frame.Notification.Body, neighbourDepth1,
			"r5: the delivered frame keeps the neighbouring field intact")

		again := f.s3Emit(t, "task-s3-r5-closebracket-2", entry.Body)
		require.Equal(t, entry.Body+s3RunSuffix, again.Body,
			"r5: repeat masking of the masked text is stable — only the emitter's own suffix is appended, no leaked suffix survives")
		s3AssertNoCarrierFragments(t, again.Title, again.Body, "]Seven9!", "repeat-masked close-bracket")
	})

	// The over-mask variant (report counterexample 1's `[` twin): the data's
	// leading `[` must not make the scanner consume the neighbouring model
	// field — over-masking is also a defect.
	t.Run("open_bracket_data_no_overmask", func(t *testing.T) {
		f := s3NewFixture(t)
		openBracket := `{\"password\":[\u0022[Seven9!\u0022],\"model\":\"m\"}`
		entry := f.s3Emit(t, "task-s3-r5-openbracket", openBracket)
		s3AssertMasked(t, entry.Title, entry.Body, "[Seven9!", "persisted open-bracket")
		require.Contains(t, entry.Body, neighbourDepth1,
			"r5: the scanner must not over-consume the neighbouring model field")
		frame := s3FrameFor(t, f, entry.ID)
		s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, "[Seven9!", "delivered open-bracket")
		require.Contains(t, *frame.Notification.Body, neighbourDepth1,
			"r5: the delivered frame keeps the neighbouring field intact (no over-mask)")
	})

	// The related escape spelling (report): \ supplies the backslash
	// that escapes the embedded quote; the following \" must not be taken
	// as the closing delimiter.
	t.Run("u005c_backslash_before_escaped_quote", func(t *testing.T) {
		f := s3NewFixture(t)
		u005c := `{\"password\":\"xx\u005c\"Seven9!\",\"model\":\"m\"}`
		entry := f.s3Emit(t, "task-s3-r5-u005c", u005c)
		s3AssertMasked(t, entry.Title, entry.Body, "Seven9!", "persisted u005c")
		require.Contains(t, entry.Body, neighbourDepth1,
			"r5: the neighbouring non-secret field survives unchanged")
		frame := s3FrameFor(t, f, entry.ID)
		s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, "Seven9!", "delivered u005c")
	})

	// Cut-off variants (report: cutting the input after Seven9! also left
	// the leak). Only complete removal is asserted on an unparseable
	// fragment, per the r4 recommendation's shape.
	t.Run("cut_off_variants", func(t *testing.T) {
		for _, cut := range []struct {
			name, text, secret string
		}{
			{"close_bracket_after_secret", `{\"password\":[\u0022]Seven9!`, "]Seven9!"},
			{"u005c_after_secret", `{\"password\":\"xx\u005c\"Seven9!`, "Seven9!"},
		} {
			t.Run(cut.name, func(t *testing.T) {
				f := s3NewFixture(t)
				entry := f.s3Emit(t, "task-s3-r5-cut-"+cut.name, cut.text)
				s3AssertNoCarrierFragments(t, entry.Title, entry.Body, cut.secret, "persisted cut "+cut.name)
				frame := s3FrameFor(t, f, entry.ID)
				s3AssertNoCarrierFragments(t, frame.Notification.Title, *frame.Notification.Body, cut.secret, "delivered cut "+cut.name)
			})
		}
	})

	// The counterexample at the second escaping depth (r5 closure list:
	// "their cut-off/nested variants").
	t.Run("nested_depth_2", func(t *testing.T) {
		f := s3NewFixture(t)
		text := s3jsonEscape(t, closeBracket, 1)
		entry := f.s3Emit(t, "task-s3-r5-nested", text)
		s3AssertMasked(t, entry.Title, entry.Body, "]Seven9!", "persisted nested depth 2")
		require.Contains(t, entry.Body, neighbourDepth2,
			"r5: the neighbouring non-secret field survives at the second depth")
		frame := s3FrameFor(t, f, entry.ID)
		s3AssertMasked(t, frame.Notification.Title, *frame.Notification.Body, "]Seven9!", "delivered nested depth 2")
		require.Contains(t, *frame.Notification.Body, neighbourDepth2,
			"r5: the delivered frame keeps the neighbour intact at the second depth")
	})
}

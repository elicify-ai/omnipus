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
		Cause:       text + " — run aborted",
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

// s3AssertMasked runs the fragment oracle on one carrier's title and body:
// no window of four or more characters of the value survives, and the
// `[redacted]` replacement is present.
func s3AssertMasked(t *testing.T, title, body, secret, where string) {
	t.Helper()
	for _, w := range s2SecretWindows(secret) {
		require.NotContains(t, title, w,
			"%s title: a fragment of the carrier value survives (window %q) — §15.1 M3 must mask the COMPLETE carrier value (S3/F3)", where, w)
		require.NotContains(t, body, w,
			"%s body: a fragment of the carrier value survives (window %q) — §15.1 M3 must mask the COMPLETE carrier value (S3/F3)", where, w)
	}
	require.Contains(t, body, "[redacted]",
		"%s body: the carrier value's replacement is present", where)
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
			// whitespace around every token, then encoder-escaped.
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
				fixtures = append(fixtures, fixture{
					name:      "marshal_indent_" + val.name + "_" + depth.name,
					text:      s3jsonEscape(t, inner, depth.depth),
					secret:    val.secret,
					neighbour: s3jsonEscape(t, `"model":"m"`, depth.depth),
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
		// the real producer, so the two passes are the real ones.
		f := s3NewFixture(t)
		entry := f.s3Emit(t, "task-s3-r3-idem", `{"password":12345,"model":"m"}`)
		s3AssertMasked(t, entry.Title, entry.Body, "12345", "first pass")
		require.Contains(t, entry.Body, s3jsonEscape(t, `"model":"m"`, 0),
			"the neighbouring non-secret field survives the first pass")

		again := f.s3Emit(t, "task-s3-r3-idem-2", entry.Body)
		require.Equal(t, entry.Body, again.Body,
			"§15.1: masking the already-masked text changes nothing — no extra closing bracket after [redacted]")
		require.NotContains(t, again.Body, "]]",
			"R3-3: the bare-value replacement does not grow a closing bracket on the second pass")
		require.Contains(t, again.Body, s3jsonEscape(t, `"model":"m"`, 0),
			"the neighbouring non-secret field survives the second pass")
	})
}

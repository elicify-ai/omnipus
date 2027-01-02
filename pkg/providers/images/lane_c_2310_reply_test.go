package images

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"net/http"
	"strings"
	"testing"

	"golang.org/x/image/webp"
)

const laneCMiB = 1024 * 1024 // Same byte unit as GetMaxMediaSize's default.

// T-20: URL-only vendor replies may look like a result, but the only server
// requests must be the one POST and the separately verified direct control.
func TestLaneC2310AddressOnlyRepliesAreNeverFollowed(t *testing.T) {
	for _, p := range laneCProbes {
		t.Run(p.provider, func(t *testing.T) {
			target, nTarget := laneCTarget(t)
			body := laneCAnswer(t, map[string]any{"url": target.URL + "/remote-picture.png"}, nil)
			source, nSource := laneCRespond(t, 200, body)
			got, err := laneCCaller(t, laneCConnection(p.provider, 1024), source.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
			if a, b := nSource.Load(), nTarget.Load(); a != 1 || b != 0 {
				t.Errorf("provider requests/image URL requests = %d/%d, want 1/0", a, b)
			}
			laneCFailure(t, got, err, CaseNoUsablePicture, "other")
		})
	}
}

// T-25: kept bytes are identical for the three allowed image formats, not a
// transcoded image or simply a matching magic number.
func TestLaneC2310ValidPNGJPEGAndWebPAreAcceptedUnchanged(t *testing.T) {
	// A single-pixel lossless VP8L picture, independently validated below.
	wp, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	if err != nil {
		t.Fatal(err)
	}
	if decoded, err := webp.Decode(bytes.NewReader(wp)); err != nil || decoded.Bounds() != image.Rect(0, 0, 1, 1) {
		t.Fatalf("synthetic WebP fixture is not a valid single pixel: %v", err)
	}
	for _, tc := range []struct {
		media string
		data  []byte
	}{
		{"image/png", laneCPNG(t, 1, 1, color.White)}, {"image/jpeg", laneCJPEG(t, color.White)}, {"image/webp", wp},
	} {
		t.Run(tc.media, func(t *testing.T) {
			got, err := laneCPictureCall(t, laneCImageBody(t, tc.data, tc.media, 0), int64(len(tc.data)))
			laneCResult(t, got, err, tc.data, [3]*int{})
		})
	}
}

func laneCImageBody(t *testing.T, data []byte, media string, padding int) []byte {
	t.Helper()
	item := map[string]any{"b64_json": base64.StdEncoding.EncodeToString(data), "media_type": media}
	if padding > 0 {
		item["image_edit_details"] = strings.Repeat("x", padding)
	}
	return laneCAnswer(t, item, nil)
}

func laneCPictureCall(t *testing.T, body []byte, maxBytes int64) (Result, error) {
	t.Helper()
	p := laneCProbes[0]
	srv, count := laneCRespond(t, 200, body)
	got, err := laneCCaller(t, laneCConnection(p.provider, maxBytes), srv.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
	if got := count.Load(); got != 1 {
		t.Errorf("requests sent for picture answer = %d, want 1", got)
	}
	return got, err
}

// T-25, Created picture #2 and #4-5: make each threshold independently
// decisive even when the picture is otherwise completely valid.
func TestLaneC2310PictureAndWholeAnswerHaveIndependentSizeCaps(t *testing.T) {
	pic := laneCPNG(t, 1, 1, color.White)
	maxBytes := int64(len(pic))
	base := laneCImageBody(t, pic, "image/png", 0)
	wireCap := base64.StdEncoding.EncodedLen(len(pic)) + 16*laneCMiB
	// Adding a one-character field measures only the fixture's JSON overhead;
	// the cap comes from the spec, not from either Caller response.
	overhead := len(laneCImageBody(t, pic, "image/png", 1)) - 1
	for _, tc := range []struct {
		name     string
		max      int64
		wireSize int
		padding  int
		refuse   bool
	}{
		{"picture under by one", maxBytes + 1, 0, 0, false},
		{"picture exactly at cap", maxBytes, 0, 0, false},
		{"picture over by one", maxBytes - 1, 0, 0, true},
		{"limit picture plus 15 MiB metadata", maxBytes, 0, 15 * laneCMiB, false},
		{"wire one below cap", maxBytes, wireCap - 1, wireCap - 1 - overhead, false},
		{"wire exactly at cap", maxBytes, wireCap, wireCap - overhead, false},
		{"wire one over cap", maxBytes, wireCap + 1, wireCap + 1 - overhead, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := base
			if tc.padding > 0 {
				body = laneCImageBody(t, pic, "image/png", tc.padding)
			}
			if tc.wireSize != 0 && len(body) != tc.wireSize {
				t.Fatalf("bad wire fixture: size %d, want %d", len(body), tc.wireSize)
			}
			got, err := laneCPictureCall(t, body, tc.max)
			if tc.refuse {
				laneCFailure(t, got, err, CaseNoUsablePicture, "other")
			} else {
				laneCResult(t, got, err, pic, [3]*int{})
			}
		})
	}
}

// T-25, Created picture #6 (encoding/type checks). HTTP and JSON are
// complete; the separate truncated HTTP body in T-16 must give dropped.
// Pixel count (row #3) and full decoding (including a half PNG in row #6)
// are checked by the tool, not by this Caller.
func TestLaneC2310CompleteRepliesWithoutUsablePictureAreRefused(t *testing.T) {
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"absent image", []byte(`{"data":[]}`)},
		{"null image", []byte(`{"data":[{"b64_json":null}]}`)},
		{"empty image", laneCImageBody(t, nil, "image/png", 0)},
		{"text with PNG claim", laneCImageBody(t, []byte("not a picture"), "image/png", 0)},
		{"GIF with PNG claim", []byte(`{"data":[{"b64_json":"R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7","media_type":"image/png"}]}`)},
		{"broken base64", []byte(`{"data":[{"b64_json":"@@@"}]}`)},
		{"wrong field type", []byte(`{"data":[{"b64_json":123}]}`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := laneCPictureCall(t, tc.body, 1024)
			laneCFailure(t, got, err, CaseNoUsablePicture, "other")
		})
	}
}

// 18:09Z ruling: the published picture rejection uses nested type/code and
// moderation_details. No refusal has been measured on the ChatGPT endpoint.
func TestLaneC2310DocumentedImageModerationRefusalKeepsItsKind(t *testing.T) {
	p := laneCProbes[1]
	for _, tc := range []struct {
		name, response string
		failure        FailureCase
		kind           FailureKind
	}{
		{"documented refusal", `{"error":{"type":"image_generation_user_error","code":"moderation_blocked","moderation_details":{"moderation_stage":"input","categories":["harassment"]}}}`, CaseContentRules, "refused"},
		{"same status without refusal code", `{"error":{"type":"image_generation_user_error","code":"invalid_request"}}`, CaseProviderError, "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, count := laneCRespond(t, http.StatusBadRequest, []byte(tc.response))
			got, err := laneCCaller(t, laneCConnection(p.provider, 1024), srv.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
			if n := count.Load(); n != 1 {
				t.Errorf("refused request count = %d, want 1", n)
			}
			laneCFailure(t, got, err, tc.failure, tc.kind)
		})
	}
}

// 18:12Z: the item-level location in a 200 response is a ruling, not a
// measured refusal. The classification comes from documented codes, not
// a fixture message containing words commonly associated with moderation.
func TestLaneC2310ContentRulesInsideHTTP200AreRefusalsPerConnection(t *testing.T) {
	for _, tc := range []struct {
		probe     laneCProbe
		itemError map[string]any
	}{
		{laneCProbes[0], map[string]any{"code": "content_policy_violation"}},
		{laneCProbes[1], map[string]any{"type": "image_generation_user_error", "code": "moderation_blocked", "moderation_details": map[string]any{"moderation_stage": "input", "categories": []string{"harassment"}}}},
		{laneCProbes[2], map[string]any{"code": 1027, "message": "output content flagged as sensitive"}},
	} {
		t.Run(tc.probe.provider, func(t *testing.T) {
			body := laneCAnswer(t, map[string]any{"error": tc.itemError}, nil)
			srv, count := laneCRespond(t, 200, body)
			got, err := laneCCaller(t, laneCConnection(tc.probe.provider, 1024), srv.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(tc.probe))
			if n := count.Load(); n != 1 {
				t.Errorf("requests on content refusal = %d, want 1", n)
			}
			laneCFailure(t, got, err, CaseContentRules, "refused")
		})
	}
}

// FR-17: missing usage members stay nil, whereas a reported zero is retained.
func TestLaneC2310PartialUsageNeverEstimatesMissingNumbers(t *testing.T) {
	picture := laneCPNG(t, 1, 1, color.White)
	for _, p := range laneCProbes {
		t.Run(p.provider, func(t *testing.T) {
			body := laneCAnswer(t, map[string]any{"b64_json": base64.StdEncoding.EncodeToString(picture)},
				map[string]any{p.inputField: 0, "total_tokens": 9})
			srv, count := laneCRespond(t, 200, body)
			got, err := laneCCaller(t, laneCConnection(p.provider, int64(len(picture))), srv.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
			zero, total := 0, 9
			laneCResult(t, got, err, picture, [3]*int{&zero, nil, &total})
			if n := count.Load(); n != 1 {
				t.Errorf("requests on valid picture with partial usage = %d, want 1", n)
			}
		})
	}
}

// 18:09Z: MiniMax code 2056 means usage limit exceeded, from the vendor's
// published error codes, not a recorded failure. The H3 example checks the
// item error; this numerical item fixture is synthetic, not a wire recording.
func TestLaneC2310DocumentedMiniMaxPlanLimitIsNotOutOfCredit(t *testing.T) {
	p := laneCProbes[2]
	body := laneCAnswer(t, map[string]any{"error": map[string]any{"code": 2056, "message": "usage limit exceeded"}}, nil)
	srv, count := laneCRespond(t, 200, body)
	got, err := laneCCaller(t, laneCConnection(p.provider, 1024), srv.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
	if n := count.Load(); n != 1 {
		t.Errorf("requests on MiniMax plan limit = %d, want 1", n)
	}
	laneCFailure(t, got, err, CasePlanUsedUp, "plan_used_up")
}

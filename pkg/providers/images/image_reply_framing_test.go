package images

import (
	"fmt"
	"image/color"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestImageReplyDistinguishesCompleteInvalidJSONFromACutConnection(t *testing.T) {
	picture := laneCPNG(t, 1, 1, color.White)
	valid := laneCImageBody(t, picture, "image/png", 0)
	const partial = `{"data":[`
	for _, tc := range []struct {
		name string
		body []byte
		cut  bool
		kind FailureKind
		want FailureCase
	}{
		{"complete picture", valid, false, "", ""},
		{"complete malformed JSON", []byte(partial), false, KindOther, CaseNoUsablePicture},
		{"complete picture followed by junk", append(append([]byte(nil), valid...), []byte(" junk")...), false, KindOther, CaseNoUsablePicture},
		{"connection cuts the declared body", []byte(partial), true, KindConnectionDropped, CaseDropped},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("provider request method = %s, want POST", r.Method)
				}
				posts.Add(1)
				laneCDrain(t, r)
				if tc.cut {
					laneCDrop(t, w, fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(valid), tc.body))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Content-Length", strconv.Itoa(len(tc.body)))
				w.WriteHeader(http.StatusOK)
				laneCWrite(t, w, tc.body)
			}))
			t.Cleanup(peer.Close)
			p := laneCProbes[0]
			got, err := laneCCaller(t, laneCConnection(p.provider, 1024), peer.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
			require.EqualValues(t, 1, posts.Load(), "each response comes from one request, with no automatic retry")
			if tc.want == "" {
				laneCResult(t, got, err, picture, [3]*int{})
				return
			}
			// FR-34: only the dropped-connection kind offers the retry link.
			laneCFailure(t, got, err, tc.want, tc.kind)
		})
	}
}

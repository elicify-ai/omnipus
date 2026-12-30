package images

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// FR-08 and #2310 row 4: a live list preserves usable rows and presents
// readable names without forwarding arbitrary-length names or control text.
func TestA2OpenRouterModelListBoundsNamesAndOmitsUnusableIDs(t *testing.T) {
	const id = "fixture/affected"
	// Row 4 distinguishes the 200-byte id limit from the 100-character
	// display limit. The accented characters make bytes and runes differ.
	id199 := "fixture/" + strings.Repeat("é", 95) + "a"
	id200, id201 := id199+"b", id199+"bc"
	name99 := strings.Repeat("é", 99)
	name100, name101 := name99+"窗", name99+"窗🙂"
	for _, tc := range []struct {
		test, id, name, wantName string
		omit                     bool
	}{
		{test: "name-99", id: id, name: name99, wantName: name99},
		{test: "name-100", id: id, name: name100, wantName: name100},
		{test: "name-101", id: id, name: name101, wantName: name100},
		{test: "name-far-too-long", id: id, name: name100 + strings.Repeat("x", 16*1024), wantName: name100},
		{test: "controls-dropped-before-counting", id: id, name: "\x00" + name99 + "\n窗\t🙂", wantName: name100},
		{test: "controls-do-not-remove-words", id: id, name: "Forest\x00 and\n streams\t", wantName: "Forest and streams"},
		{test: "empty-name-uses-id", id: id, name: "\x00\n\t", wantName: id},
		{test: "id-199-bytes", id: id199, name: "Image model", wantName: "Image model"},
		{test: "id-200-bytes", id: id200, name: "Image model", wantName: "Image model"},
		{test: "id-201-bytes", id: id201, name: "Image model", omit: true},
		{test: "id-control", id: "fixture/one\x00two", name: "Image model", omit: true},
	} {
		t.Run(tc.test, func(t *testing.T) {
			const goodID, goodName = "fixture/ordinary", "Café 中文"
			entry := func(id, name string) map[string]any {
				return map[string]any{"id": id, "name": name, "supported_parameters": map[string]any{"aspect_ratio": []string{"1:1"}}}
			}
			body, err := json.Marshal(map[string]any{"data": []any{entry(tc.id, tc.name), entry(goodID, goodName)}})
			require.NoError(t, err)
			var gets atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/api/v1/images/models" {
					http.NotFound(w, r)
					return
				}
				gets.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(body)
			}))
			t.Cleanup(server.Close)

			got, err := openRouterModels(t.Context(), "", server.URL, 5*time.Second)
			require.NoError(t, err)
			require.EqualValues(t, 1, gets.Load())
			ordinary := Model{ID: goodID, Name: goodName}
			if tc.omit {
				require.Len(t, got, 1, "leave out the unusable ID, without shortening or cleaning it into a different ID")
				require.Equal(t, []Model{ordinary}, got)
				return
			}
			require.Len(t, got, 2)
			require.Equal(t, ordinary, got[1], "an unaffected neighboring model stays unchanged")
			require.Equal(t, tc.id, got[0].ID, "keep the entire usable model ID")
			require.Nil(t, got[0].CanChange, "the fixture does not report editing support")
			require.True(t, got[0].Name == tc.wantName, "display name must exactly match the retained characters or the fallback ID")
		})
	}
}

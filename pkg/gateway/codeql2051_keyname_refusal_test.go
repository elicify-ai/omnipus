package gateway

// Oracle: coordination decisions/2026-12-04-ca-2051-credential-names.md,
// be996527932bd4d58c90378068a732880f2b48bb, Addendum 16:42Z and condition 1.
// Direct Go callers must get ErrInvalidName before any write. JSON callers
// keep today's U+FFFD replacement; that valid name is stored and deletable.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// codeQL2051InvalidNameRefusal replaces only the existing invalid_utf-8
// member's old Set-then-DELETE oracle. All other members use their old body.
func codeQL2051InvalidNameRefusal(t *testing.T, name string) {
	t.Helper()
	require.False(t, utf8.ValidString(name), "instrument: the Go name must contain the original invalid byte")
	store := codeQL2051CredStore(t, t.TempDir())
	existing := map[string]string{
		"existing-key-2051": "existing-value-2051",
		"k�x":               "replacement-name-value-2051",
	}
	for key, value := range existing {
		require.NoError(t, store.Set(key, value), "instrument: seed a real valid credential")
		got, err := store.Get(key)
		require.NoError(t, err, "instrument: the seeded credential must decrypt")
		require.Equal(t, value, got, "instrument: verify the exact seeded value")
	}
	before, err := os.ReadFile(store.Path())
	require.NoError(t, err)
	require.NotEmpty(t, before, "instrument: compare a real populated encrypted file")

	writes := 0
	restore := fileutil.SetWriteFaultForTest(func(path string, _ []byte) error {
		if filepath.Clean(path) == filepath.Clean(store.Path()) {
			writes++
		}
		return nil // Observe, never prevent, the real write.
	})
	t.Cleanup(restore)

	setErr := store.Set(name, "refused-value-2051")
	after, readErr := os.ReadFile(store.Path())
	require.NoError(t, readErr, "the existing store remains readable after refusal")
	assert.Error(t, setErr, "CA addendum: Store.Set must refuse an invalid UTF-8 name")
	assert.Zero(t, writes, "CA addendum: refusal must happen before any store-file write")
	assert.Equal(t, before, after, "CA condition 1: the complete store file, including every existing encrypted entry, must be byte-identical")
	for key, value := range existing {
		got, getErr := store.Get(key)
		assert.NoError(t, getErr, "CA condition 1: existing entry %q still decrypts under its original name", key)
		assert.Equal(t, value, got, "CA condition 1: existing entry %q keeps its exact value", key)
	}

	t.Run("typed_error_contract", func(t *testing.T) {
		t.Fatal("BLOCKED: credentials.ErrInvalidName not implemented — required by decisions/2026-12-04-ca-2051-credential-names.md at be99652, Addendum 16:42Z; replace this check with errors.Is when the developer supplies the sentinel")
	})
}

func TestCodeQL2051_CredentialRESTNormalizesInvalidUTF8NameAndStaysDeletable(t *testing.T) {
	withEdition(t, config.EditionCore)
	api, _ := codeQL2051LoopAPI(t)
	const existingKey = "existing-key-2051"
	const existingValue = "existing-value-2051"
	const rawName = "k\xffx"
	const normalizedName = "k�x" // CA option A: JSON replaces the invalid byte with U+FFFD.
	const storedValue = "normalized-value-2051"
	require.NoError(t, api.credStore.Set(existingKey, existingValue))
	before, err := os.ReadFile(api.credStore.Path())
	require.NoError(t, err)

	// Do not json.Marshal the request: that would replace the invalid byte
	// in the fixture, before the real handler has a chance to decode it.
	body := "{\"key\":\"" + rawName + "\",\"value\":\"" + storedValue + "\"}"
	require.False(t, utf8.ValidString(body), "instrument: raw invalid bytes must reach the real JSON decoder")
	request := httptest.NewRequest(http.MethodPost, "/api/v1/credentials", strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request = withReAuthAdmin(t, api, request)
	response := httptest.NewRecorder()
	api.HandleCredentials(response, request)
	require.Equal(t, http.StatusCreated, response.Code, "CA option A: the decoded valid name is stored, not refused with 400: %s", response.Body.String())
	var reply map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &reply))
	var reportedName string
	require.NoError(t, json.Unmarshal(reply["key"], &reportedName))
	require.Equal(t, normalizedName, reportedName, "the response names the exact U+FFFD replacement")
	got, err := api.credStore.Get(normalizedName)
	require.NoError(t, err)
	require.Equal(t, storedValue, got, "the real store holds the exact value under the normalized name")
	_, err = api.credStore.Get(rawName)
	var missing *credentials.NotFoundError
	require.ErrorAs(t, err, &missing, "the raw invalid name was never stored")
	require.Equal(t, rawName, missing.Name)
	got, err = api.credStore.Get(existingKey)
	require.NoError(t, err)
	require.Equal(t, existingValue, got, "the unrelated existing credential remains intact")

	remove := codeQL2051WithUser(httptest.NewRequest(http.MethodDelete,
		"/api/v1/credentials/"+url.PathEscape(normalizedName), nil))
	require.Equal(t, "/api/v1/credentials/"+normalizedName, remove.URL.Path, "instrument: real URL decoding preserves the valid replacement name")
	removed := httptest.NewRecorder()
	api.HandleCredentials(removed, remove)
	require.Equal(t, http.StatusOK, removed.Code, "CA option A: the stored U+FFFD name stays deletable")
	_, err = api.credStore.Get(normalizedName)
	missing = nil
	require.ErrorAs(t, err, &missing)
	require.Equal(t, normalizedName, missing.Name)
	after, err := os.ReadFile(api.credStore.Path())
	require.NoError(t, err)
	require.Equal(t, before, after, "adding then deleting only the normalized name preserves all original store bytes")
}

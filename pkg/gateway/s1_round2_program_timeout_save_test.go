package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// Oracle: #1960 RED round 2, D / pod F-3. Blank/zero account-check timeout
// saves as 20, on create AND edit in Settings -> Programs. Run no account
// check: these probes use definition-save routes, never credential routes.
func s1Round2CustomProgramPayload(t *testing.T, timeoutMember string) gen.ProgramCustomRequest {
	t.Helper()
	var req gen.ProgramCustomRequest
	raw := `{"display_name":"Acme","program_words":["acme"],"token_variables":["ACME_TOKEN"],"network_sites":["api.acme.example"],"identity_check":{"program_word":"acme","args":["whoami"]` + timeoutMember + `}}`
	require.NoError(t, json.Unmarshal([]byte(raw), &req))
	return req
}

func TestS1Round2ProgramsCustomSaveTimeoutDefaults(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut} {
		t.Run(method, func(t *testing.T) {
			for _, row := range []struct {
				name, timeoutMember string
				want                int
				invalid             bool
			}{
				{"omitted_defaults_to_20", "", 20, false},
				{"zero_defaults_to_20", `,"timeout_seconds":0`, 20, false},
				{"minimum_1_retained", `,"timeout_seconds":1`, 1, false},
				{"minimum_plus_1_retained", `,"timeout_seconds":2`, 2, false},
				{"explicit_20_retained", `,"timeout_seconds":20`, 20, false},
				{"maximum_minus_1_retained", `,"timeout_seconds":29`, 29, false},
				{"maximum_30_retained", `,"timeout_seconds":30`, 30, false},
				{"negative_refused", `,"timeout_seconds":-1`, 0, true},
				{"31_refused", `,"timeout_seconds":31`, 0, true},
			} {
				t.Run(row.name, func(t *testing.T) {
					f := pgPersonAPI(t)
					req := s1Round2CustomProgramPayload(t, row.timeoutMember)
					path := "/api/v1/programs"
					wantStatus := http.StatusCreated
					if method == http.MethodPut {
						// A successful person create proves auth and the real save
						// path before testing revisioned edits of the same entry.
						seed, err := json.Marshal(s1Round2CustomProgramPayload(t, `,"timeout_seconds":20`))
						require.NoError(t, err)
						created := pgProgramsSessionCall(t, f, http.MethodPost, path, string(seed))
						require.Equal(t, http.StatusCreated, created.Code, "valid seed create: %s", created.Body.String())
						var entry gen.ProgramEntry
						require.NoError(t, json.Unmarshal(created.Body.Bytes(), &entry))
						require.NotEmpty(t, entry.Id)
						req.Revision = &entry.Revision
						path += "/" + entry.Id
						wantStatus = http.StatusOK
					}
					raw, err := json.Marshal(req)
					require.NoError(t, err)
					before, err := os.ReadFile(f.api.configPath())
					require.NoError(t, err)
					w := pgProgramsSessionCall(t, f, method, path, string(raw))
					after, err := os.ReadFile(f.api.configPath())
					require.NoError(t, err)
					if row.invalid {
						require.Equal(t, http.StatusBadRequest, w.Code, "D: out-of-range timeout: %s", w.Body.String())
						var refusal gen.ErrorResponse
						require.NoError(t, json.Unmarshal(w.Body.Bytes(), &refusal))
						require.Contains(t, refusal.Error, "timeout", "D: field-specific timeout refusal")
						require.Equal(t, before, after, "D: invalid definition save must not change config.json")
						return
					}
					require.Equal(t, wantStatus, w.Code, "D: empty/zero uses the default, not HTTP 400: %s", w.Body.String())
					var entry gen.ProgramEntry
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &entry))
					require.NotNil(t, entry.IdentityCheck)
					require.NotNil(t, entry.IdentityCheck.TimeoutSeconds)
					require.Equal(t, row.want, *entry.IdentityCheck.TimeoutSeconds, "D: response has the normalized timeout")

					// Inspect raw persisted data, NOT programs.Lookup or a run-time
					// account check that could hide a stored zero with its fallback.
					var persisted config.Config
					require.NoError(t, json.Unmarshal(after, &persisted))
					require.Len(t, persisted.Programs.Entries, 1)
					stored := persisted.Programs.Entries[0]
					require.Equal(t, entry.Id, stored.ID)
					require.NotNil(t, stored.IdentityCheck)
					require.Equal(t, row.want, stored.IdentityCheck.TimeoutSeconds, "D: timeout is saved, not defaulted only at execution")
					require.Equal(t, "acme", stored.IdentityCheck.ProgramWord)
					require.Equal(t, []string{"whoami"}, stored.IdentityCheck.Args)
					t.Logf("%s %s saved timeout_seconds=%d in config.json", method, path, row.want)
				})
			}
		})
	}
}

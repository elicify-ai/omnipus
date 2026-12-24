package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestBE2OutageDecode_SchemaAndFields(t *testing.T) {
	ok := `{"report_id":"6f1c2b8e-3c1a-4b8e-9f2d-1a2b3c4d5e6f","kind":"offline",` +
		`"started_at":"2026-12-23T11:59:00Z","last_confirmed_at":"2026-12-23T11:58:59Z",` +
		`"ended_at":"2026-12-23T12:00:00Z","reconnect_attempts":3,"page_reloaded":false}`
	f, msg, serverErr := decodeOutageReport([]byte(ok))
	assert.False(t, serverErr)
	assert.Empty(t, msg)
	assert.Equal(t, "6f1c2b8e-3c1a-4b8e-9f2d-1a2b3c4d5e6f", f.ReportID)
	assert.Equal(t, "offline", f.Kind)
	assert.Equal(t, 3, f.ReconnectAttempts)

	for name, body := range map[string]string{
		"unknown field":     `{"report_id":"6f1c2b8e-3c1a-4b8e-9f2d-1a2b3c4d5e6f","kind":"offline","started_at":"2026-12-23T11:59:00Z","last_confirmed_at":"2026-12-23T11:58:59Z","ended_at":"2026-12-23T12:00:00Z","reconnect_attempts":0,"page_reloaded":false,"note":"x"}`,
		"unknown kind":      `{"report_id":"6f1c2b8e-3c1a-4b8e-9f2d-1a2b3c4d5e6f","kind":"other","started_at":"2026-12-23T11:59:00Z","last_confirmed_at":"2026-12-23T11:58:59Z","ended_at":"2026-12-23T12:00:00Z","reconnect_attempts":0,"page_reloaded":false}`,
		"negative attempts": `{"report_id":"6f1c2b8e-3c1a-4b8e-9f2d-1a2b3c4d5e6f","kind":"offline","started_at":"2026-12-23T11:59:00Z","last_confirmed_at":"2026-12-23T11:58:59Z","ended_at":"2026-12-23T12:00:00Z","reconnect_attempts":-1,"page_reloaded":false}`,
		"missing report id": `{"kind":"offline","started_at":"2026-12-23T11:59:00Z","last_confirmed_at":"2026-12-23T11:58:59Z","ended_at":"2026-12-23T12:00:00Z","reconnect_attempts":0,"page_reloaded":false}`,
		"not a json object": `[]`,
	} {
		_, msg, serverErr := decodeOutageReport([]byte(body))
		assert.False(t, serverErr, name)
		assert.NotEmpty(t, msg, name)
	}
}

func TestBE2OutageHandler_EndToEnd(t *testing.T) {
	now := time.Now().UTC()
	body := fmt.Sprintf(`{"report_id":"0b7e4a52-9d1c-4f3e-8a6b-2c5d7e9f1a3b","kind":"server_unreachable",`+
		`"started_at":%q,"last_confirmed_at":%q,"ended_at":%q,"reconnect_attempts":2,"page_reloaded":true}`,
		now.Add(-30*time.Second).Format(time.RFC3339Nano), now.Add(-31*time.Second).Format(time.RFC3339Nano),
		now.Format(time.RFC3339Nano))
	a := &restAPI{}
	w := httptest.NewRecorder()
	a.HandleConnectionOutageReport(w, be2OutageRequest("be2-outage-e2e", body))
	assert.Equal(t, http.StatusNoContent, w.Code, w.Body.String())

	w = httptest.NewRecorder()
	a.HandleConnectionOutageReport(w, be2OutageRequest("be2-outage-e2e", `{"report_id":"x"}`))
	assert.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), outageInvalidCode, "§14.4: schema failures answer invalid_outage_report")
}

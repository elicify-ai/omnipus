package gateway

import (
	"encoding/json"
	"net/http"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
)

// outageReportSchema is the inbound schema the report body must match
// (notifications spec §14.4; additionalProperties false, so an unknown
// field is a 400 in every validation mode).
const outageReportSchema = "ConnectionOutageReport"

// HandleConnectionOutageReport serves POST
// /api/v1/client-events/connection-outage (§14.4). It is registered behind
// withAuth; serveOutageReport holds every rule.
func (a *restAPI) HandleConnectionOutageReport(w http.ResponseWriter, r *http.Request) {
	serveOutageReport(w, r, outageReports, decodeOutageReport, time.Now())
}

// decodeOutageReport validates raw against the ConnectionOutageReport schema
// whatever gateway.validate_inbound says (the schema is the only check on
// field names and types), then decodes it into the generated type.
func decodeOutageReport(raw []byte) (outageReportFacts, string, bool) {
	if msg, serverErr := validateBodyAgainstSchema(outageReportSchema, raw); msg != "" {
		if serverErr {
			return outageReportFacts{}, "the outage report could not be checked", true
		}
		return outageReportFacts{}, "the outage report does not match its schema: " + msg, false
	}
	var body gen.ConnectionOutageReport
	if err := json.Unmarshal(raw, &body); err != nil {
		return outageReportFacts{}, "the outage report could not be read", false
	}
	return outageReportFacts{
		ReportID:          body.ReportId.String(),
		Kind:              string(body.Kind),
		StartedAt:         body.StartedAt,
		LastConfirmedAt:   body.LastConfirmedAt,
		EndedAt:           body.EndedAt,
		ReconnectAttempts: body.ReconnectAttempts,
		PageReloaded:      body.PageReloaded,
	}, "", false
}

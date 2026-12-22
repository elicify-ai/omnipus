package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/stretchr/testify/require"
)

// The observer retains the real recorder/deadline capabilities. It only
// records actual commitment/body calls; it never replaces capture or stream.
type b8FileWriteObserver struct {
	*packageDeadlineRecorder
	events []string
}

func (w *b8FileWriteObserver) WriteHeader(code int) {
	w.events = append(w.events, fmt.Sprintf("header:%d", code))
	w.packageDeadlineRecorder.WriteHeader(code)
}

func (w *b8FileWriteObserver) Write(body []byte) (int, error) {
	w.events = append(w.events, "body")
	return w.packageDeadlineRecorder.Write(body)
}

func b8ObservedFileGET(t *testing.T, chain http.Handler, cookie, path string, w *b8FileWriteObserver) packageHTTP {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil).WithContext(packageCtx(t))
	r.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: cookie})
	chain.ServeHTTP(w, r)
	return packageHTTP{Code: w.Code, Body: w.Body.Bytes(), Hdr: w.Header()}
}

// Brief8 item8 / base I17,I26,I34 / FR-016: coded JSON is allowed AFTER an
// audit refusal, but no file header or byte may precede the audit decision.
// This is the actual registered file route, not the POST export handler.
func TestB8ExportFile_AuditBeforeBytesAndHTTPPlanStale(t *testing.T) {
	probe := &b8FileWriteObserver{packageDeadlineRecorder: newPackageDeadlineRecorder()}
	n, err := probe.Write([]byte("observer positive control"))
	require.NoError(t, err)
	require.Equal(t, len("observer positive control"), n)
	require.Equal(t, []string{"body"}, probe.events, "the instrument detects an actual early write")
	_, chain, owner, other := bindingFixture(t)
	plan, _ := bindingCreate(t, chain, owner)
	bindingCreate(t, chain, other) // control: the other user really authenticates
	const unknownID = "483920a8-6074-47e1-a59f-59b82e7997c0"
	require.NotEqual(t, unknownID, plan.PlanId.String())
	path := "/api/v1/packages/export/plan/" + plan.PlanId.String() + "/file"
	for _, failAudit := range []bool{true, false} {
		name := "success_control"
		if failAudit {
			name = "audit_failure"
		}
		t.Run(name, func(t *testing.T) {
			w := &b8FileWriteObserver{packageDeadlineRecorder: newPackageDeadlineRecorder()}
			audits := 0
			var auditSHA string
			packageT5.AuditWrite = func(operation string, fields map[string]string) error {
				audits++
				require.Equal(t, "export", operation)
				require.Equal(t, plan.PlanId.String(), fields["plan_id"])
				require.Equal(t, "agent=1", fields["counts"])
				require.Empty(t, w.events, "audit must decide before ANY file response header or body byte")
				w.events = append(w.events, "audit")
				auditSHA = fields["package_sha256"]
				if failAudit {
					return errAuditFailed
				}
				return nil
			}
			got := b8ObservedFileGET(t, chain, owner, path, w)
			require.Equal(t, 1, audits, "one real export audit attempt, not a bypassed callback")
			require.Greater(t, len(w.events), 1, "the registered route really wrote its answer through the observer")
			require.Equal(t, "audit", w.events[0])
			if failAudit {
				requirePackageStatus(t, got, http.StatusInternalServerError, "audit_failed")
				require.Empty(t, got.Hdr.Get("Content-Disposition"), "no attachment after audit refusal")
				require.Contains(t, got.Hdr.Get("Content-Type"), "application/json")
				require.NotContains(t, got.Hdr.Get("Content-Type"), "octet-stream")
				require.NotContains(t, w.events, "header:200", "success was never committed")
				return
			}
			planIDRequireDownload(t, got, plan.FileName)
			require.Equal(t, "header:200", w.events[1], "successful file headers follow the audit")
			require.Contains(t, w.events, "body")
			require.Equal(t, sha256hex(got.Body), auditSHA, "the audited file is the one actually streamed")
			manifest, files := decodePackageBytes(t, got.Body)
			require.Equal(t, map[string]any{"agent": float64(1)}, manifest["counts"])
			require.Equal(t, d1Body(2000), files[agentSoulPath(specSourceID)])
		})
	}
	for _, tc := range []struct{ name, cookie, path string }{
		{"unknown_plan", owner, "/api/v1/packages/export/plan/" + unknownID + "/file"},
		{"foreign_plan", other, path},
	} {
		t.Run(tc.name+"_http", func(t *testing.T) {
			audits := 0
			packageT5.AuditWrite = func(string, map[string]string) error {
				audits++
				return errAuditFailed
			}
			w := &b8FileWriteObserver{packageDeadlineRecorder: newPackageDeadlineRecorder()}
			got := b8ObservedFileGET(t, chain, tc.cookie, tc.path, w)
			requirePackageStatus(t, got, http.StatusConflict, "plan_stale")
			require.Equal(t, 0, audits, "stale plans refuse before export/audit")
			require.Empty(t, got.Hdr.Get("Content-Disposition"))
			require.NotContains(t, got.Hdr.Get("Content-Type"), "octet-stream")
			require.NotContains(t, w.events, "header:200")
		})
	}
}

//go:build s1seams

package agent

import (
	"context"
	"encoding/json"
	"image/color"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
	"github.com/stretchr/testify/require"
)

func TestCreateImageHardCutAtAutoApprovalAuditSendsNoRequest(t *testing.T) {
	const controlID, cutID = "audit-picture-control", "audit-picture-cut"
	picture := imagefixture.Picture(t, color.NRGBA{B: 149, A: 255})
	wire, requests := hardCutAuditPictureProvider(t, picture)
	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		cfg.Sandbox.AutoApprove = true
		cfg.Sandbox.ToolPolicies["create_image"] = "ask"
	}, loopImageStep(loopImageCall(controlID, controlID, "audit-control.png")), loopImageTerminal(),
		loopImageStep(loopImageCall(cutID, cutID, "audit-cut.png")), loopImageTerminal())
	f.tool.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{"create_image": "ask"}})

	// A small audit file forces the real writer to rotate on the target row.
	// The rotation observation is synchronous, within the write, before the
	// original writer resumes. Nothing replaces the actual audit or tool.
	dir := t.TempDir()
	writer, err := audit.NewLogger(audit.LoggerConfig{Dir: dir, MaxSizeBytes: 1, AuditLogRequested: true})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, writer.Close()) })
	f.loop.auditLogger = writer
	controlSID, control := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, control, "uncut Auto-approved picture completed"))
	require.EqualValues(t, 1, requests.Load(), "the positive control hits the provider with a complete request")
	before := wire.Load()
	require.Positive(t, before, "the loopback listener detects request bytes before body parsing")
	f.assertDisk(t, "audit-control.png", picture)
	f.assertCount(t, controlSID, 1)

	held := newLoopImageGate()
	defer held.unblock()
	original := slog.Default()
	stdWriter, stdFlags := log.Writer(), log.Flags()
	// SetDefault bridges the standard logger into slog. Calling the old
	// default handler from here would route back through that same bridge.
	sink := slog.NewTextHandler(os.Stderr, nil)
	slog.SetDefault(slog.New(hardCutAuditRotation{Handler: sink, held: held, ctx: t.Context(), dir: dir}))
	t.Cleanup(func() {
		slog.SetDefault(original)
		log.SetOutput(stdWriter)
		log.SetFlags(stdFlags)
	})
	sid, turn := f.start(t, loopImageChat)
	loopImageAwait(t, held.arrived, "the real Auto-approval audit write is in progress")
	require.Equal(t, []string{cutID}, f.started(sid), "the picture tool was already shown as started")
	require.Equal(t, "running", f.savedCall(t, sid, cutID).Status)
	require.Equal(t, before, wire.Load(), "the tool sent no request before its approval write")
	cut, err := f.loop.InterruptSessionHard(sid, ScopeSelfOnly, "hard cut")
	require.NoError(t, err)
	require.Len(t, cut, 1, "hard cut selected the turn held inside its approval write")
	held.unblock()
	require.NoError(t, loopImageAwait(t, turn, "hard-cut picture turn completed"))

	require.Equal(t, before, wire.Load(), "provider received picture request bytes after the hard cut, including any partial headers")
	require.EqualValues(t, 1, requests.Load(), "only the control sent a complete picture request")
	f.assertDisk(t, "audit-cut.png", nil)
	f.assertCount(t, sid, 0)
	meta, err := f.store.GetMeta(sid)
	require.NoError(t, err)
	require.Equal(t, session.ModelTokens{}, meta.Stats.ByModel[imagefixture.Model], "no picture usage was accounted")
	require.Zero(t, meta.Stats.Cost, "the cut picture did not book a cost")
	require.Equal(t, "cancelled", f.savedCall(t, sid, cutID).Status)
	require.ElementsMatch(t, []string{"agent:" + loopImageAgent + ":session:" + controlSID, "agent:" + loopImageAgent + ":session:" + sid},
		hardCutAuditApprovedSessions(t, dir), "one real approval audit row per started picture, including the cut one")
}

// Only the successful real writer's rotation inside the target typed audit
// emission is held. The same Handler delegates all original log output.
// This is an in-process observation, not a fault against a shared logger.
type hardCutAuditRotation struct {
	slog.Handler
	held *loopImageGate
	ctx  context.Context
	dir  string
}

func (h hardCutAuditRotation) Enabled(context.Context, slog.Level) bool { return true }

func (h hardCutAuditRotation) Handle(ctx context.Context, record slog.Record) error {
	if record.Message == "Audit log rotated" && insideToolAutoApprovalAudit() {
		record.Attrs(func(attr slog.Attr) bool {
			if attr.Key == "to" && filepath.Dir(attr.Value.String()) == h.dir {
				h.held.wait(h.ctx)
				return false
			}
			return true
		})
	}
	if h.Handler.Enabled(ctx, record.Level) {
		return h.Handler.Handle(ctx, record)
	}
	return nil
}

func insideToolAutoApprovalAudit() bool {
	var pcs [24]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, "/pkg/audit.EmitToolAutoApproved") {
			return true
		}
		if !more {
			return false
		}
	}
}

func hardCutAuditApprovedSessions(t *testing.T, dir string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "audit*.jsonl"))
	require.NoError(t, err)
	var sessions []string
	for _, path := range paths {
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			var entry audit.Entry
			require.NoError(t, json.Unmarshal([]byte(line), &entry))
			if entry.Event == audit.EventToolAutoApproved && entry.Tool == "create_image" {
				sessions = append(sessions, entry.SessionID)
			}
		}
	}
	return sessions
}

func hardCutAuditPictureProvider(t *testing.T, picture []byte) (wire, complete *atomic.Int64) {
	t.Helper()
	wire, complete = &atomic.Int64{}, &atomic.Int64{}
	reply := loopImageReply(picture)
	peer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var args map[string]any
		if err := json.NewDecoder(r.Body).Decode(&args); err != nil {
			http.Error(w, "fixture: expected one JSON picture request", http.StatusBadRequest)
			return
		}
		complete.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if _, err := w.Write(reply.Body); err != nil {
			t.Errorf("fixture: write picture reply: %v", err)
		}
	}))
	peer.Listener = hardCutAuditCountingListener{Listener: peer.Listener, total: wire}
	peer.Start()
	t.Cleanup(peer.Close)
	imagefixture.WithAddress(t, func(_, _ string) string { return peer.URL })
	return wire, complete
}

type hardCutAuditCountingListener struct {
	net.Listener
	total *atomic.Int64
}

func (l hardCutAuditCountingListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return hardCutAuditCountingConn{Conn: conn, total: l.total}, nil
}

type hardCutAuditCountingConn struct {
	net.Conn
	total *atomic.Int64
}

func (c hardCutAuditCountingConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.total.Add(int64(n))
	return n, err
}

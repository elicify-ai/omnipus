package gateway

// RED — mail panel HTTP routes. Oracles are docs/internal/specs/email-mail-view-spec.md
// §2.3, MC-5, MC-6, MC-8, MC-13, MC-16, MC-20, MC-22, MC-27, round-2 MAJ-008.
// Expectations were written from that spec, not from a handler (there is no
// mail handler yet). A path that still falls through to the stock library's
// "404 page not found" is not a mail route: HandleWorkspaces already answers
// unknown /workspaces/{id}/… tails that way, and that answer is not the spec.

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

const (
	mailRedToken  = "mail-red-token"
	mailRedWS     = "ws-mail"
	mailRedAgent  = "mia"
	mailRedOrigin = "http://mail.example.test"
)

// Closed set from §2.3 / MC-8. A body that names anything else is wrong.
var mailUpstreamClasses = map[string]bool{
	"timeout": true, "dns": true, "connect_refused": true, "auth_failed": true,
	"tls": true, "folder_missing": true, "server_error": true,
}

// mailRedIP counts issued client IPs. The pool must never repeat within the
// process: the mail routes share several per-IP rate limiters with a 60 s
// window (MC-20 mutations, MC-44 mint, preview serve), so a wide
// `-run Mail` run issues far more requests than a small fixed pool holds,
// and a reused IP carries another test's spent hits into the next window —
// refusing an early request and failing the limit-boundary tests with
// "request N of 10 was already 429". 10.0.0.0/8 holds 2^24 unique
// addresses (16.7M calls before any wrap — beyond any test process);
// tests that need a FIXED client IP call nextMailIP() once and hold the
// value the limiter will see.
var mailRedIP atomic.Uint32

func nextMailIP() string {
	n := mailRedIP.Add(1)
	return fmt.Sprintf("10.%d.%d.%d", (n>>16)&0xff, (n>>8)&0xff, n&0xff)
}

type mailRedEnv struct {
	api *restAPI
	mux *http.ServeMux
}

func newMailRedEnv(t *testing.T) *mailRedEnv {
	t.Helper()
	return newMailRedEnvOpts(t, false)
}

// newMailRedEnvOpts is newMailRedEnv on an audited restAPI when audited is
// set — the expiry-grants rows' ended-event oracle needs an auditor to be
// reachable at all (CA ruling 20 Dec 22:52Z: expiry audited saved: true,
// FR-088). Everything else is identical: homePath, the mailbox fixture, the
// workspace doc and the boot replay all key on the API's own homePath, which
// does not move.
func newMailRedEnvOpts(t *testing.T, audited bool) *mailRedEnv {
	t.Helper()
	var api *restAPI
	if audited {
		api = newTestRestAPIWithHomeAudited(t)
	} else {
		api = newTestRestAPIWithHome(t)
	}
	t.Setenv("OMNIPUS_BEARER_TOKEN", mailRedToken)
	store := newUnlockedStore(t, api.homePath)
	require.NoError(t, store.Set(mailboxCredKey(mailRedAgent, mailRedWS), "s3cret"))
	api.credStore = store
	cfg := api.agentLoop.GetConfig()
	cfg.Gateway.PublicURL = mailRedOrigin
	cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{
		ID: mailRedAgent, Name: "Mia", Type: config.AgentTypeCustom, Home: api.homePath,
	})
	cfg.Mailboxes = config.MailboxesConfig{
		mailRedAgent: {
			mailRedWS: {
				Enabled: true, WorkspaceID: mailRedWS,
				IMAPHost: "127.0.0.1", IMAPPort: 59991,
				SMTPHost: "127.0.0.1", SMTPPort: 59991,
				Username:    "mailbox@test.local",
				PasswordRef: mailboxCredKey(mailRedAgent, mailRedWS),
			},
		},
	}
	seedWorkspaceFile(t, api.homePath, mailRedWS)
	mux := http.NewServeMux()
	api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})
	env := &mailRedEnv{api: api, mux: mux}
	// Boot replay: production establishes the process-wide mail runtime
	// before any request can reach the pooled path (gateway.go::
	// loadConfigAndProvider → initGatewayMailRuntime; initializeAgentLoop
	// then publishes the live loop). Without it the pool's
	// establishment-time credential resolver
	// (mail_runtime.go::resolveCredentials) reads an unbooted holder and
	// answers "config not wired yet", so every pooled operation fails
	// before any dial — the sweep's duration_ms=1 / socket_count=-1
	// instrument rows, mislabeled class "dns" by the classifier. Seeding
	// order matters: credStore and the mailbox rows exist above, so the
	// resolver sees exactly what a booted gateway sees.
	bootTestMailRuntime(t, env)
	return env
}

func mailDo(mux *http.ServeMux, method, path, ip string, authed bool, body string) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.RemoteAddr = ip + ":4321"
	req.Header.Set("Content-Type", "application/json")
	if authed {
		req.Header.Set("Authorization", "Bearer "+mailRedToken)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func stdlibNotFound(rec *httptest.ResponseRecorder) bool {
	return rec.Code == http.StatusNotFound && strings.TrimSpace(rec.Body.String()) == "404 page not found"
}

// requireMailLive fails the test when the path is not a mail handler yet.
// The stock 404 is HandleWorkspaces' unknown-tail answer, or the mux default.
func requireMailLive(t *testing.T, mux *http.ServeMux, method, path, spec string) {
	t.Helper()
	rec := mailDo(mux, method, path, nextMailIP(), true, "")
	if stdlibNotFound(rec) {
		t.Fatalf("BLOCKED: %s %s not implemented — required by %s", method, path, spec)
	}
}

func mailFoldersPath() string {
	return "/api/v1/workspaces/" + mailRedWS + "/mail/" + mailRedAgent + "/folders"
}

func mailMessagesPath(folder string) string {
	return mailFoldersPath() + "/" + folder + "/messages"
}

func decodeMailErr(t *testing.T, rec *httptest.ResponseRecorder) gen.ErrorResponse {
	t.Helper()
	var er gen.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &er); err != nil {
		t.Fatalf("status %d body is not ErrorResponse (%v): %s", rec.Code, err, rec.Body.String())
	}
	return er
}

func assertNoUpstreamLeak(t *testing.T, body string) {
	t.Helper()
	for _, leak := range []string{"127.0.0.1", "connection refused", "dial tcp", "imap", "smtp"} {
		if strings.Contains(strings.ToLower(body), leak) {
			t.Fatalf("MC-8: raw upstream text %q leaked into the body: %s", leak, body)
		}
	}
}

func TestMailRoutes_UnauthenticatedIs401(t *testing.T) {
	env := newMailRedEnv(t)
	// §2.3: every /api/v1 mail route is session-authenticated. Checked only
	// after the route exists — a 401 from the parent /workspaces/ wrapper is
	// not this route's auth.
	routes := []struct {
		method, path, spec string
	}{
		{http.MethodGet, mailFoldersPath(), "spec §2.3 folders"},
		{http.MethodGet, mailMessagesPath("inbox") + "?limit=20", "spec §2.3 message page"},
		{http.MethodGet, mailMessagesPath("inbox") + "/uid:1:1", "spec §2.3 full message"},
		{http.MethodPost, mailMessagesPath("inbox") + "/uid:1:1/seen", "spec §2.3 seen"},
		{http.MethodGet, mailMessagesPath("inbox") + "/uid:1:1/attachments/1", "spec §2.3 attachment / MC-42"},
		{http.MethodPost, "/api/v1/workspaces/" + mailRedWS + "/mail/" + mailRedAgent + "/messages", "spec §2.3 manual send"},
		{http.MethodPut, mailMessagesPath("drafts") + "/uid:1:1", "spec §2.3 draft edit"},
		{http.MethodPost, mailMessagesPath("drafts") + "/uid:1:1/send", "spec §2.3 draft send"},
		{http.MethodDelete, mailMessagesPath("drafts") + "/uid:1:1", "spec §2.3 discard"},
		{http.MethodPost, "/api/v1/mail/html-preview-token", "spec §2.3 mint / MC-44"},
		{http.MethodGet, "/api/v1/workspaces/" + mailRedWS + "/mail/summary", "spec §2.3 summary / MC-23"},
	}
	for _, rt := range routes {
		t.Run(rt.method+" "+rt.path, func(t *testing.T) {
			requireMailLive(t, env.mux, rt.method, rt.path, rt.spec)
			rec := mailDo(env.mux, rt.method, rt.path, nextMailIP(), false, "")
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("%s: unauthenticated %s = %d, want 401. body=%s", rt.spec, rt.path, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestMailFolders_UnknownSlugIs400(t *testing.T) {
	env := newMailRedEnv(t)
	path := mailMessagesPath("trash")
	requireMailLive(t, env.mux, http.MethodGet, path, "MC-5 / spec §2.3")
	rec := mailDo(env.mux, http.MethodGet, path, nextMailIP(), true, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("MC-5: folder slug trash = %d, want 400. body=%s", rec.Code, rec.Body.String())
	}
	er := decodeMailErr(t, rec)
	if er.Error == "" {
		t.Fatal("MC-5: 400 body has an empty ErrorResponse.error")
	}
}

func TestMailMessages_LimitBoundaries(t *testing.T) {
	// MC-6: limit <= 0 defaults to 20; limit > 100 is clamped to 100.
	// §2.3's "400 (limit out of range)" is the non-numeric case. A numeric
	// limit of 101 must not be rejected — MC-6 is the machine constraint (T18).
	env := newMailRedEnv(t)
	base := mailMessagesPath("inbox")
	requireMailLive(t, env.mux, http.MethodGet, base, "MC-6 / spec §2.3")
	over := mailDo(env.mux, http.MethodGet, base+"?limit=101", nextMailIP(), true, "")
	if over.Code == http.StatusBadRequest {
		t.Fatalf("MC-6: limit=101 was rejected (%s); the spec clamps it to 100", over.Body.String())
	}
	bad := mailDo(env.mux, http.MethodGet, base+"?limit=abc", nextMailIP(), true, "")
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("spec §2.3: non-numeric limit = %d, want 400. body=%s", bad.Code, bad.Body.String())
	}
	zero := mailDo(env.mux, http.MethodGet, base+"?limit=0", nextMailIP(), true, "")
	if zero.Code == http.StatusBadRequest {
		t.Fatalf("MC-6: limit=0 was rejected; the spec defaults it to 20. body=%s", zero.Body.String())
	}
}

func TestMailMessage_MalformedRefIs400(t *testing.T) {
	env := newMailRedEnv(t)
	path := mailMessagesPath("inbox") + "/not-a-ref"
	requireMailLive(t, env.mux, http.MethodGet, path, "spec §2.3 malformed ref")
	rec := mailDo(env.mux, http.MethodGet, path, nextMailIP(), true, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("spec §2.3: malformed ref = %d, want 400. body=%s", rec.Code, rec.Body.String())
	}
}

func TestMailMessage_MessageIDOver998Is400(t *testing.T) {
	// §2.3: Message-ID validation is <…@…>, at most 998 bytes, no CR/LF.
	env := newMailRedEnv(t)
	id := strings.Repeat("a", 999) + "@x.test"
	path := mailMessagesPath("inbox") + "/mid:" + id
	requireMailLive(t, env.mux, http.MethodGet, mailMessagesPath("inbox")+"/uid:1:1", "DS-4 / spec §2.3")
	rec := mailDo(env.mux, http.MethodGet, path, nextMailIP(), true, "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("DS-4: Message-ID longer than 998 bytes = %d, want 400. body=%s", rec.Code, rec.Body.String())
	}
}

func TestMailFolders_UpstreamFailureIs502Class(t *testing.T) {
	// MC-8: nothing is listening on 127.0.0.1:59991, so the dial is refused at once.
	// The body carries one closed error class and no raw upstream text.
	env := newMailRedEnv(t)
	path := mailFoldersPath()
	requireMailLive(t, env.mux, http.MethodGet, path, "MC-8 / spec §2.3")
	rec := mailDo(env.mux, http.MethodGet, path, nextMailIP(), true, "")
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("MC-8: unreachable mail server = %d, want 502. body=%s", rec.Code, rec.Body.String())
	}
	er := decodeMailErr(t, rec)
	if er.Code == nil || !mailUpstreamClasses[*er.Code] {
		got := "<nil>"
		if er.Code != nil {
			got = *er.Code
		}
		t.Fatalf("MC-8: ErrorResponse.code = %s, want one of timeout|dns|connect_refused|auth_failed|tls|folder_missing|server_error", got)
	}
	if *er.Code != "connect_refused" {
		t.Fatalf("MC-8: dialing 127.0.0.1:59991 (nothing listening) coded %s, want connect_refused", *er.Code)
	}
	assertNoUpstreamLeak(t, rec.Body.String())
}

func TestMailPairMissing_Is404WithoutLeak(t *testing.T) {
	// MC-13: a pair with no mailbox is 404, and the body does not describe
	// another mailbox. This workspace was never seeded.
	env := newMailRedEnv(t)
	path := "/api/v1/workspaces/missing-ws/mail/mia/folders"
	requireMailLive(t, env.mux, http.MethodGet, mailFoldersPath(), "MC-13 / spec §2.3")
	rec := mailDo(env.mux, http.MethodGet, path, nextMailIP(), true, "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("MC-13: pair with no mailbox = %d, want 404. body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "mailbox@test.local") || strings.Contains(rec.Body.String(), mailRedWS) {
		t.Fatalf("MC-13: 404 leaked another pair's mailbox: %s", rec.Body.String())
	}
}

func TestMailSend_ValidationBeforeDial(t *testing.T) {
	env := newMailRedEnv(t)
	path := "/api/v1/workspaces/" + mailRedWS + "/mail/" + mailRedAgent + "/messages"
	requireMailLive(t, env.mux, http.MethodPost, path, "MC-22 / MC-27 / spec §2.3")

	empty := gen.MailSendRequest{To: []string{}, Subject: "s", BodyMarkdown: "hello"}
	raw, err := json.Marshal(empty)
	require.NoError(t, err)
	rec := mailDo(env.mux, http.MethodPost, path, nextMailIP(), true, string(raw))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("US-5 AS-2: empty To = %d, want 400. body=%s", rec.Code, rec.Body.String())
	}

	addrs := make([]string, 51)
	for i := range addrs {
		addrs[i] = fmt.Sprintf("person%d@example.test", i)
	}
	over := gen.MailSendRequest{To: addrs, Subject: "s", BodyMarkdown: "hello"}
	raw, err = json.Marshal(over)
	require.NoError(t, err)
	rec = mailDo(env.mux, http.MethodPost, path, nextMailIP(), true, string(raw))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("MC-27: 51st recipient = %d, want 400 before any SMTP connection. body=%s", rec.Code, rec.Body.String())
	}

	huge := gen.MailSendRequest{To: []string{"a@example.test"}, Subject: "s", BodyMarkdown: strings.Repeat("x", (1<<20)+1)}
	raw, err = json.Marshal(huge)
	require.NoError(t, err)
	rec = mailDo(env.mux, http.MethodPost, path, nextMailIP(), true, string(raw))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("MC-22: body of 1 MiB+1 = %d, want 400 and nothing transmitted. body=%s", rec.Code, rec.Body.String())
	}
}

func TestMailDraftEdit_PathAndBodyUIDMismatchIs400(t *testing.T) {
	// Round-2 MAJ-008: a uid: path and the body precondition must agree.
	// Disagreement is 400, not a silent accept. This is decided before IMAP.
	env := newMailRedEnv(t)
	path := mailMessagesPath("drafts") + "/uid:5:9"
	requireMailLive(t, env.mux, http.MethodPut, path, "spec §2.3 MAJ-008")
	body := gen.MailDraftUpdateRequest{
		To: []string{"a@example.test"}, Subject: "s", BodyMarkdown: "hello",
		Uidvalidity: 4, Uid: 9, KeepAttachmentParts: []int{},
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	rec := mailDo(env.mux, http.MethodPut, path, nextMailIP(), true, string(raw))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("MAJ-008: path uidvalidity 5 vs body 4 = %d, want 400. body=%s", rec.Code, rec.Body.String())
	}
}

func TestMailDraftSend_UnreachableIs502NotStale(t *testing.T) {
	// MC-8 on the panel-send route: 127.0.0.1:59991 refuses the dial. That is not
	// MC-16's stale_draft 409 — staleness is a fact about a draft the server
	// still listed, and this mailbox cannot be listed. A 409 here would send
	// the human to re-approve mail the server never showed them.
	// MC-16's 409 itself needs a draft whose uid moved under a server this
	// package can dial. pkg/email's imapDial seam is unexported, so that case
	// cannot be staged from here; the path/body 400 above is the pre-dial half.
	env := newMailRedEnv(t)
	path := mailMessagesPath("drafts") + "/uid:1:1/send"
	requireMailLive(t, env.mux, http.MethodPost, path, "MC-8 / spec §2.3 panel send")
	body := gen.MailDraftSendRequest{
		To: []string{"a@example.test"}, Subject: "s", BodyMarkdown: "hello",
		Uidvalidity: 1, Uid: 1,
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	rec := mailDo(env.mux, http.MethodPost, path, nextMailIP(), true, string(raw))
	if rec.Code == http.StatusConflict {
		t.Fatalf("MC-8: an unreachable mailbox was reported as stale_draft. body=%s", rec.Body.String())
	}
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("MC-8: panel send to a refused IMAP port = %d, want 502. body=%s", rec.Code, rec.Body.String())
	}
	er := decodeMailErr(t, rec)
	if er.Code == nil || *er.Code != "connect_refused" {
		got := "<nil>"
		if er.Code != nil {
			got = *er.Code
		}
		t.Fatalf("MC-8: panel send code = %s, want connect_refused", got)
	}
}

func TestMailMutations_EleventhRequestIs429(t *testing.T) {
	// MC-20: a dedicated limiter, 10 requests/minute per IP. The 11th is 429
	// with Retry-After. The first ten may fail for other reasons (no live
	// SMTP); they must not be 429, or the window is not 10.
	env := newMailRedEnv(t)
	path := "/api/v1/workspaces/" + mailRedWS + "/mail/" + mailRedAgent + "/messages"
	requireMailLive(t, env.mux, http.MethodPost, path, "MC-20 / spec §2.3")
	body := `{"to":["a@example.test"],"subject":"s","body_markdown":"hello"}`
	ip := nextMailIP()
	for i := 1; i <= 10; i++ {
		rec := mailDo(env.mux, http.MethodPost, path, ip, true, body)
		if rec.Code == http.StatusTooManyRequests {
			t.Fatalf("MC-20: request %d of 10 was already 429 — the limit is not 10/minute", i)
		}
	}
	rec := mailDo(env.mux, http.MethodPost, path, ip, true, body)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("MC-20: 11th mutating request = %d, want 429. body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("MC-20: 429 is missing Retry-After")
	}
}

func TestMailPreviewMint_NinthIs429AndMintNeverDials(t *testing.T) {
	// RE-DERIVED for the metadata-only mint (w5 spec §2.4 orders the pinned
	// preview assertions re-derived for metadata-only grants, never
	// weakened). The pre-wave oracle — mints 1..10 pass, the eleventh is
	// 429 — pinned MC-44's 10/min per-IP limiter, observable only while a
	// failed eager mint left the token table empty. Since US-6.3 the mint
	// SUCCEEDS and dials nothing, so live message tokens accumulate and
	// MC-13's frozen per-session control fires first: "message cap 8, ninth
	// mint 429/no eviction". Both protections are pinned here in their new
	// form:
	//   - mints 1..8 succeed with a token (the cap boundary proven from
	//     below, not a corpus of refusals);
	//   - mints 9 AND 10 are 429 with the cap's actionable text — and the
	//     tenth still refusing proves the refusal evicted nothing (an
	//     evicting cap would let mint 10 back in). The cap refusal carries
	//     its actionable text instead of Retry-After: MC-13/US-6.4 require
	//     only "429, no eviction" of the cap, and "when" depends on when
	//     the caller closes an older preview — the limiter's 429 below is
	//     the one that carries Retry-After, as it always did;
	//   - the eleventh is STILL 429 with Retry-After — MC-44's limiter
	//     stands behind the cap (its 429 names the rate limit, not the cap);
	//   - the IMAP listener counts ZERO accepts across all eleven requests:
	//     a mint never dials, successful or refused (US-6.3/MC-12 — a
	//     strictly stronger property than the old single-refusal dial pin).
	env := newMailRedEnv(t)
	path := "/api/v1/mail/html-preview-token"
	requireMailLive(t, env.mux, http.MethodPost, path, "MC-44 / spec §2.3")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	_, portStr, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err)
	var port int
	_, err = fmt.Sscan(portStr, &port)
	require.NoError(t, err)
	cfg := env.api.agentLoop.GetConfig()
	mb := cfg.Mailboxes[mailRedAgent][mailRedWS]
	mb.IMAPPort = port
	cfg.Mailboxes[mailRedAgent][mailRedWS] = mb
	var dials atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			dials.Add(1)
			_ = c.Close()
		}
	}()

	body := fmt.Sprintf(`{"workspace_id":%q,"agent_id":%q,"folder":"inbox","message_ref":"uid:1:1","load_remote":false}`, mailRedWS, mailRedAgent)
	ip := nextMailIP()
	for i := 1; i <= 8; i++ {
		rec := mailDo(env.mux, http.MethodPost, path, ip, true, body)
		if rec.Code != http.StatusOK {
			t.Fatalf("MC-13: mint %d of 8 = %d, want 200 — the cap boundary must be proven from below. body=%s", i, rec.Code, rec.Body.String())
		}
		var minted struct {
			Token string `json:"token"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &minted))
		if len(minted.Token) < 43 {
			t.Fatalf("MC-43: mint %d token %q is shorter than a 256-bit base64url value", i, minted.Token)
		}
	}
	for _, nth := range []int{9, 10} {
		rec := mailDo(env.mux, http.MethodPost, path, ip, true, body)
		if rec.Code != http.StatusTooManyRequests {
			t.Fatalf("MC-13: mint %d = %d, want 429 — the per-session cap refuses the ninth live token", nth, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "too many concurrent previews") {
			t.Fatalf("MC-13: mint %d refusal must be the CAP's actionable text, not another limiter's: %s", nth, rec.Body.String())
		}
	}
	rec := mailDo(env.mux, http.MethodPost, path, ip, true, body)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("MC-44: 11th mint = %d, want 429 — the 10/min limiter stands behind the cap. body=%s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("MC-44: 429 is missing Retry-After")
	}
	if strings.Contains(rec.Body.String(), "too many concurrent previews") {
		t.Fatalf("MC-44: the 11th refusal must be the LIMITER's (the cap fired at 9), got the cap text: %s", rec.Body.String())
	}
	if dials.Load() != 0 {
		t.Fatalf("US-6.3/MC-12: a metadata mint dialed IMAP (%d accepts) — a mint dials nothing, successful or refused", dials.Load())
	}
}

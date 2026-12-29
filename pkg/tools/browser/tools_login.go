package browser

// tools_login.go: browser_login keeps the signed-in state of a website and puts
// it back later. It never types: a password is typed by browser_type.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	loginToolName = "browser_login"
	// loginWaitLimit is how long save, load and clear wait for each other.
	loginWaitLimit = 30 * time.Second
	// loginWorkTimeout is the time one action gets in the browser.
	loginWorkTimeout = 30 * time.Second
)

var savedLoginName = regexp.MustCompile(`^[\p{L}\p{M}\p{N} _-]{1,40}$`)

// LoginAccess is what the tools that work with logins need from the program
// around them. The resolver that RegisterTools gets implements it.
type LoginAccess interface {
	// LoginStore returns the encrypted store. exists is false when there is
	// none yet.
	LoginStore() (store *credentials.Store, exists bool, err error)
	// LoginUse says whether this run may type the login named reference.
	LoginUse(ctx context.Context, reference string) tools.LoginUse
	// MayAskForLogin reports whether the agent of this call may use
	// request_secret, with or without a question.
	MayAskForLogin(ctx context.Context) bool
}

// LoginMasker puts a password on the program's masking list. The resolver of the
// running program implements it.
type LoginMasker interface {
	MaskLogin(password string)
}

// LoginApprover asks a person to approve a login for the task of a run. The
// resolver of the running program implements it.
type LoginApprover interface {
	// AskLoginApproval waits for the answer, without a time limit of its own. It
	// ends with the turn. true means that the use of the login has to be checked
	// again: it was approved, or replaced while the question was open. false
	// means that it stays not approved, also because this run may not wait.
	AskLoginApproval(ctx context.Context, ask tools.LoginApprovalAsk) bool
}

var errNoLoginAccess = errors.New("browser: the logins are not connected to this tool")

func loginAccess(res ManagerResolver) (LoginAccess, error) {
	access, ok := res.(LoginAccess)
	if !ok {
		return nil, errNoLoginAccess
	}
	return access, nil
}

// storeState is the word for a store that can't be used.
func storeState(err error) string {
	if errors.Is(err, credentials.ErrStoreLocked) {
		return "locked"
	}
	return "damaged"
}

// LoginTool is browser_login.
type LoginTool struct {
	tools.BaseTool
	browserAudit
	res ManagerResolver
}

func (t *LoginTool) Name() string                 { return loginToolName }
func (t *LoginTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *LoginTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *LoginTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"action": map[string]any{
				"type": "string",
				"enum": []string{"save", "load", "list", "clear", "delete"},
			},
			"name": map[string]any{
				"type":        "string",
				"description": "Name of the saved login (save, load, delete).",
			},
		},
		"required": []string{"action"},
	}
}

// loginCall is one call of browser_login.
type loginCall struct {
	t      *LoginTool
	ctx    context.Context
	logins *credentials.SavedLogins
	turnScope
	agentID string
	name    string
}

func (c *loginCall) fail(format string, args ...any) *tools.ToolResult {
	return tools.ErrorResult(loginToolName + ": " + fmt.Sprintf(format, args...))
}

func (t *LoginTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	action, _ := args["action"].(string)
	name, _ := args["name"].(string)
	c := &loginCall{t: t, ctx: ctx, agentID: tools.ToolAgentID(ctx), name: strings.TrimSpace(name)}

	work := map[string]func(tab, call context.Context) *tools.ToolResult{
		"save": c.save, "load": c.load, "clear": c.clear, "delete": c.delete,
	}[action]
	if work == nil && action != "list" {
		return noSuchOption(loginToolName, action, []string{"save", "load", "list", "clear", "delete"})
	}
	if needsName := action == "save" || action == "load" || action == "delete"; needsName && !savedLoginName.MatchString(c.name) {
		return c.fail(`name must have 1 to 40 letters, digits, spaces, "-" or "_". Nothing was done.`)
	}

	scope, failure := resolveTurnScope(ctx, t.res, &t.browserAudit, loginToolName)
	if failure != nil {
		return failure
	}
	c.turnScope = scope
	defer c.mgr.EnterCall()()
	if result := controlledResult(ctx, c.mgr, c.key, c.owner, loginToolName, &t.browserAudit); result != nil {
		return result
	}
	access, err := loginAccess(t.res)
	if err != nil {
		return c.fail("%s", err)
	}
	store, exists, err := access.LoginStore()
	if err == nil && !exists && action == "save" {
		err = errors.New("there is no encrypted store")
	}
	if err != nil {
		return c.storeFailed(err)
	}
	if exists {
		c.logins = credentials.NewSavedLogins(store)
	}
	if action == "list" {
		return c.list()
	}

	if action != "delete" {
		done, waitErr := oneLoginAtATime(ctx, c.key)
		if errors.Is(waitErr, errLoginBusy) {
			return c.fail("another agent is saving or loading a login in this browser. Nothing was done. Try again in a moment.")
		}
		if waitErr != nil {
			return c.fail("%s", waitErr)
		}
		defer done()
		// A person may have taken the wheel during the wait.
		if result := controlledResult(ctx, c.mgr, c.key, c.owner, loginToolName, &t.browserAudit); result != nil {
			return result
		}
	}
	deferred, release := leaseWrite(ctx, c.mgr, c.key, c.owner, c.agentID, loginToolName)
	if deferred != nil {
		return deferred
	}
	defer release()
	t.recordBrowserAction(ctx, c.key, c.owner, loginToolName, hostOfActiveTab(c.mgr, c.sid))

	tab, err := c.mgr.SessionContext(ctx, c.sid)
	if err != nil {
		return c.fail("%s", err)
	}
	if action == "save" || action == "clear" { // the others don't need the open page
		if dialog := c.mgr.blockedByDialog(tab); dialog != nil {
			return tools.ErrorResult(dialogBlockedError(loginToolName, dialog).Error())
		}
	}
	call, cancel := context.WithTimeout(ctx, loginWorkTimeout)
	defer cancel()
	return work(tab, call)
}

func (c *loginCall) storeFailed(err error) *tools.ToolResult {
	logger.ErrorCF("browser", "The store for saved logins can't be used", map[string]any{
		"agent_id": c.agentID, "workspace_id": c.key.WorkspaceID(), "error": err.Error(),
	})
	return c.fail("the store for saved logins is not available (%s). Nothing was done.", storeState(err))
}

func (c *loginCall) noSuchLogin() *tools.ToolResult {
	return c.fail("there is no saved login named %q for you here.", c.name)
}

// ---------------------------------------------------------------------------
// The actions
// ---------------------------------------------------------------------------

func (c *loginCall) save(tab, call context.Context) *tools.ToolResult {
	page, cancel := within(call, tab)
	defer cancel()
	site, ok, err := siteOf(page)
	if err != nil {
		return c.fail("the open page did not answer: %s", err)
	}
	if !ok {
		return c.fail("the open page (%s) belongs to no website. Nothing was saved.", site)
	}
	state, loaded, err := readSite(page, site)
	if err != nil && !errors.Is(err, errSiteTooLarge) {
		return c.fail("%s. Nothing was saved.", err)
	}
	var contents []byte
	if err == nil {
		if contents, err = json.Marshal(state); err != nil {
			return c.fail("%s. Nothing was saved.", err)
		}
	}
	if err != nil || len(contents) > maxSavedLoginBytes {
		return c.fail("the login of this site is larger than 5 MB and was not saved.")
	}
	database, databaseErr := usesDatabase(page)
	if stayedErr := pageStayed(page, loaded); stayedErr != nil {
		return c.fail("%s. Nothing was saved.", stayedErr)
	}

	if other := c.otherSiteOf(site); other != "" {
		return c.fail("the name %q is already used for a saved login of %s. Nothing was saved. Use another name.", c.name, other)
	}
	login := credentials.SavedLogin{Name: c.name, Sites: []string{site}, SavedAt: time.Now().UTC()}
	replaced, err := c.logins.Save(c.key.WorkspaceID(), c.agentID, login, contents)
	if err != nil {
		return c.storeFailed(err)
	}
	c.t.recordLogin(c.ctx, c.key, audit.EventBrowserLoginSaved, site, "name", c.name)
	result := map[string]any{
		"success": true, "saved": c.name, "sites": login.Sites, "replaced": replaced,
		"cookies": len(state.Cookies), "local_storage": state.Entries,
	}
	switch {
	case databaseErr != nil:
		logger.WarnCF("browser", "Could not check whether a site uses IndexedDB", map[string]any{"site": site, "error": databaseErr.Error()})
		result["note"] = "It is not known whether this site also uses the browser's built-in database (IndexedDB). That part is never saved."
	case database:
		result["note"] = "This site also uses the browser's built-in database (IndexedDB). That part is not saved, so the login may not work after loading."
	}
	return jsonResult(result)
}

// otherSiteOf returns the website of the saved login that has the name already, ""
// when there is none or when it is the one of site: only that may be replaced. A
// website is scheme, host and port.
func (c *loginCall) otherSiteOf(site string) string {
	logins, err := c.logins.List(c.key.WorkspaceID(), c.agentID)
	if err != nil {
		logger.WarnCF("browser", "Not every saved login could be read before a save", map[string]any{
			"agent_id": c.agentID, "workspace_id": c.key.WorkspaceID(), "error": err.Error(),
		})
	}
	for _, login := range logins {
		if login.Name == c.name && !slices.Contains(login.Sites, site) {
			return strings.Join(login.Sites, ", ")
		}
	}
	return ""
}

func (c *loginCall) load(tab, call context.Context) *tools.ToolResult {
	state, failure := c.read()
	if failure != nil {
		return failure
	}
	var loaded, expired int
	started := false
	err := onHiddenPage(tab, call, state.Site, func(page context.Context) error {
		started = true
		var err error
		loaded, expired, err = replaceSite(page, state, time.Now())
		return err
	})
	switch {
	case err != nil && !started:
		return c.fail("the login %q was not loaded: %s. Nothing was changed.", c.name, err)
	case err != nil:
		return c.signOutAfterFailure(tab, state.Site, err)
	}
	c.t.recordLogin(c.ctx, c.key, audit.EventBrowserLoginLoaded, state.Site, "name", c.name)
	result := map[string]any{
		"success": true, "loaded": c.name, "sites": []string{state.Site},
		"entries_loaded": loaded, "entries_expired": expired,
		"note": "This does not say that the login still works. Open the page to see it.",
	}
	if shared := sharedDomains(state.Cookies); len(shared) > 0 {
		result["also_works_on_sub_sites_of"] = shared
	}
	return jsonResult(result)
}

// signOutAfterFailure removes what a broken load left behind. It has its own
// time: the call's may be over, and half a login must not stay.
func (c *loginCall) signOutAfterFailure(tab context.Context, site string, reason error) *tools.ToolResult {
	limit, cancelLimit := context.WithTimeout(context.WithoutCancel(c.ctx), signOutTimeout)
	defer cancelLimit()
	page, cancel := within(limit, tab)
	defer cancel()
	if err := signOutOf(page, site); err != nil {
		return c.fail("loading the login %q failed halfway (%s), and signing this browser out of %s failed too (%s). "+
			"Open the site and use action \"clear\".", c.name, reason, site, err)
	}
	return c.fail("loading the login %q failed halfway (%s). This browser is now signed out of %s.", c.name, reason, site)
}

func (c *loginCall) list() *tools.ToolResult {
	type entry struct {
		Name  string   `json:"name"`
		Sites []string `json:"sites"`
		Saved string   `json:"saved"`
	}
	entries := []entry{}
	if c.logins != nil {
		logins, err := c.logins.List(c.key.WorkspaceID(), c.agentID)
		if err != nil {
			return c.storeFailed(err)
		}
		for _, login := range logins {
			entries = append(entries, entry{login.Name, login.Sites, login.SavedAt.Format(time.DateOnly)})
		}
	}
	return jsonResult(map[string]any{"logins": entries, "note": "This list shows only sign-ins kept with browser_login, not " +
		"the user names and passwords a person stored. To use those, fill the website's form with browser_type and saved_login."})
}

func (c *loginCall) clear(tab, call context.Context) *tools.ToolResult {
	page, cancel := within(call, tab)
	defer cancel()
	site, ok, err := siteOf(page)
	if err != nil {
		return c.fail("the open page did not answer: %s", err)
	}
	if !ok {
		return c.fail("the open page (%s) belongs to no website. Nothing was done.", site)
	}
	if err := signOutOf(page, site); err != nil {
		return c.fail("signing out of %s did not work completely: %s", site, err)
	}
	c.t.recordLogin(c.ctx, c.key, audit.EventBrowserLoginCleared, site, "", "")
	return jsonResult(map[string]any{
		"success": true, "signed_out_of": []string{site},
		"note": "The open page may still show the old state. Load it again.",
	})
}

func (c *loginCall) delete(tab, call context.Context) *tools.ToolResult {
	if c.logins == nil {
		return c.noSuchLogin()
	}
	// The copy says what to look for in the browser. One that can't be read can
	// be deleted all the same.
	_, contents, readErr := c.logins.Read(c.key.WorkspaceID(), c.agentID, c.name)
	err := c.logins.Remove(c.key.WorkspaceID(), c.agentID, c.name)
	if errors.Is(err, credentials.ErrNoSavedLogin) {
		return c.noSuchLogin()
	}
	if err != nil {
		return c.storeFailed(err)
	}
	var state siteState
	if readErr == nil {
		readErr = json.Unmarshal(contents, &state)
	}
	c.t.recordLogin(c.ctx, c.key, audit.EventBrowserLoginDeleted, state.Site, "name", c.name)
	signedIn := false
	if readErr == nil {
		signedIn, readErr = holdsAnyOf(tab, call, &state)
	}
	switch {
	case readErr != nil:
		return tools.SilentResult(fmt.Sprintf("%s: the saved copy %q is deleted. It is not known whether this browser is still signed in there (%s).",
			loginToolName, c.name, readErr))
	case signedIn:
		return tools.SilentResult(fmt.Sprintf("%s: the saved copy %q is deleted. This browser is still signed in to %s; use action \"clear\" there to sign out.",
			loginToolName, c.name, state.Site))
	}
	return jsonResult(map[string]any{"success": true, "deleted": c.name})
}

// read returns the saved state named in the call.
func (c *loginCall) read() (*siteState, *tools.ToolResult) {
	if c.logins == nil {
		return nil, c.noSuchLogin()
	}
	_, contents, err := c.logins.Read(c.key.WorkspaceID(), c.agentID, c.name)
	if errors.Is(err, credentials.ErrNoSavedLogin) {
		return nil, c.noSuchLogin()
	}
	var state siteState
	if err == nil {
		err = json.Unmarshal(contents, &state)
	}
	if err != nil {
		return nil, c.storeFailed(err)
	}
	return &state, nil
}

// recordLogin writes the audit entry of an action with a login. what is "name"
// or "label" with its value, or empty.
func (b *browserAudit) recordLogin(ctx context.Context, key BrowsingKey, event, site, what, value string) {
	lg := b.auditLogger()
	if lg == nil {
		return
	}
	details := map[string]any{"workspace_id": key.WorkspaceID(), "site": site}
	if what != "" {
		details[what] = value
	}
	audit.EmitEntry(lg, &audit.Entry{
		Timestamp: time.Now().UTC(), Event: event, Decision: audit.DecisionAllow,
		AgentID: tools.ToolAgentID(ctx), SessionID: tools.ToolTranscriptSessionID(ctx), Details: details,
	})
}

// ---------------------------------------------------------------------------
// One at a time
// ---------------------------------------------------------------------------

var errLoginBusy = errors.New("browser: another login is being saved or loaded")

// loginWork holds one slot per workspace browser, by its key.
var loginWork sync.Map

// oneLoginAtATime waits until no other save, load or clear works in this
// workspace's browser. done must run at the end.
func oneLoginAtATime(ctx context.Context, key BrowsingKey) (done func(), err error) {
	entry, _ := loginWork.LoadOrStore(key.String(), make(chan struct{}, 1))
	slot, ok := entry.(chan struct{})
	if !ok {
		return nil, fmt.Errorf("browser: the lock for saved logins is a %T", entry)
	}
	wait := time.NewTimer(loginWaitLimit)
	defer wait.Stop()
	select {
	case slot <- struct{}{}:
		return func() { <-slot }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-wait.C:
		return nil, errLoginBusy
	}
}

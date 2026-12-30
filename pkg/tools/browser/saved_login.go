package browser

// saved_login.go: browser_type types a stored website login. The password goes
// from the encrypted store into the field and appears nowhere else.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	loginUsername = "username"
	loginPassword = "password"
	// usualLoginLabel is the name of a login that got no other one.
	usualLoginLabel = "Main account"
)

// These are around what was not done: on a page that a network rule made up, and on
// a real page that such a page can reach.
const (
	madeUpPage     = "this page, or a part of it, comes from your own network rule, not from the real website. "
	otherTabMadeUp = "another tab connected to this page shows, or showed while this page was open, a page from your own network rule, " +
		"not from the real website. "
	afterOtherTab = "Close that tab, or remove the rule and open the real page there; then open this page again, " +
		"and tell the person about it."
	withoutTheRule = "Remove the rule, open the page again, and tell the person about it."
)

// savedLogin is the login of one browser_type call. All fields of the call get
// the version that the first one read.
type savedLogin struct {
	tool string
	ctx  context.Context
	// tab is the tab that the call works in.
	tab     context.Context
	res     ManagerResolver
	key     BrowsingKey
	audit   *browserAudit
	label   string
	version *loginVersion
}

// loginVersion is one stored version of a login. It never leaves the call.
type loginVersion struct {
	site, label, username, password string
}

// newSavedLogin prepares the login of a call. label is login_label, "" when the
// agent gave none. Nothing is read yet.
func newSavedLogin(ctx, tab context.Context, tool string, res ManagerResolver, key BrowsingKey, ba *browserAudit, label string) *savedLogin {
	return &savedLogin{tool: tool, ctx: ctx, tab: tab, res: res, key: key, audit: ba, label: label}
}

// loginNotApprovedError is the refusal of a login that no person approved for the
// task. The call can ask for the approval and try again.
type loginNotApprovedError struct {
	error
	ask tools.LoginApprovalAsk
}

func (e *loginNotApprovedError) Unwrap() error { return e.error }

func (l *savedLogin) refuse(format string, args ...any) error {
	return errors.New(l.tool + ": " + fmt.Sprintf(format, args...))
}

// fillLoginJS writes the value if the page is still the right one. Check and
// filling are one step: no page can come in between. It answers with what
// happened and never with the value.
const fillLoginJS = `function(site, value) {
  var at = window.location;
  if (at.origin !== site) { return {state: 'moved', at: at.origin === 'null' ? at.href.slice(0, 200) : at.origin}; }
  var tag = this.localName, kind = tag === 'textarea' ? HTMLTextAreaElement : HTMLInputElement;
  if (!(this instanceof kind) || (tag === 'input' &&
      /^(button|submit|reset|image|hidden|checkbox|radio|file|color|range|date|time|month|week|datetime-local)$/.test(this.type))) {
    return {state: 'other'};
  }
  if (this.readOnly || this.matches(':disabled')) { return {state: 'locked'}; }
  this.focus();
  Object.getOwnPropertyDescriptor(kind.prototype, 'value').set.call(this, value);
  this.dispatchEvent(new Event('input', {bubbles: true}));
  this.dispatchEvent(new Event('change', {bubbles: true}));
  return {state: this.value === '' ? 'empty' : 'filled'};
}`

// fill types the user name or the password of the login into the element. what
// is "username" or "password". An error is the message for the agent; nothing
// was typed then, unless it says otherwise. p is asked right before whether a person
// acted in the tab.
func (l *savedLogin) fill(el *foundElement, what string, p *pointer) error {
	if what != loginUsername && what != loginPassword {
		return l.refuse("there is no option or value %q. Possible: %s, %s.", what, loginUsername, loginPassword)
	}
	if why := notFullyReal(l.tab, "The saved login was not typed. "); why != "" {
		return l.refuse("%s", why)
	}
	version, err := l.versionFor(el)
	if err != nil {
		return err
	}
	value := version.username
	if what == loginPassword {
		value = version.password
	}

	if err = p.mayChange(el.ctx); err != nil {
		return err
	}
	var answer struct{ State, At string }
	el.sent = true
	err = el.call(fillLoginJS, &answer, version.site, value)
	// The entry says that the page got the password, whatever it did then. It
	// got nothing only where the answer says so.
	refused := err == nil && (answer.State == "moved" || answer.State == "locked" || answer.State == "other")
	if what == loginPassword && !refused {
		site := ""
		if err == nil && answer.State == "filled" {
			site = version.site
		}
		rememberSignInFill(l.tab, site)
		l.audit.recordLogin(l.ctx, l.key, audit.EventBrowserPasswordFilled, version.site, "label", version.label)
	}
	if err != nil {
		// A dialog that the page opens ends the wait as canceled.
		if isPageGone(err) || isCDPTimeout(err) || l.ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return err
		}
		// Not the page's own words: a page could repeat the value in them.
		return l.refuse("the page did not take the login. It is not known whether the field was filled")
	}
	switch answer.State {
	case "filled":
	case "moved":
		return l.wrongSite(answer.At, version.site, version.label)
	case "locked":
		return l.refuse("the field can't be edited right now (it is read-only or disabled)")
	case "other":
		return l.refuse("this is not a text field, so the login was not typed")
	default:
		return l.refuse("the page emptied the field again")
	}
	return nil
}

// hasMadeUpContent reports whether a network rule of the agent gave content to
// the page that the tab shows: the page itself, a script, data or an embedded
// page. A request that a rule only blocked doesn't count. A new tab
// keeps the mark of the page that opened it.
func hasMadeUpContent(tab context.Context) bool {
	return tabAnswersOf(tab).madeUp() || openedByMadeUp(tab)
}

// notFullyReal says why nothing of the person's may go into the page of the tab, and
// nothing then was done. It is "" for a real page that no imitated one can reach.
func notFullyReal(tab context.Context, nothing string) string {
	switch {
	case hasMadeUpContent(tab):
		return madeUpPage + nothing + withoutTheRule
	case imitatedNextDoor(tab):
		return otherTabMadeUp + nothing + afterOtherTab
	}
	return ""
}

func (l *savedLogin) wrongSite(now, site, label string) error {
	return l.refuse("the open page is %s, the login %q is for %s. Nothing was typed.", now, label, site)
}

// versionFor returns the login for the page that holds the element.
func (l *savedLogin) versionFor(el *foundElement) (*loginVersion, error) {
	if v := l.version; v != nil {
		now, _, err := el.siteOf()
		if err != nil {
			return nil, err
		}
		if now != v.site {
			return nil, l.wrongSite(now, v.site, v.label)
		}
		return v, nil
	}

	access, err := loginAccess(l.res)
	if err != nil {
		return nil, l.refuse("%s", err)
	}
	store, exists, err := access.LoginStore()
	var all []credentials.CardInventoryEntry
	if err == nil && exists {
		all, err = store.CurrentWebsiteLogins(l.key.WorkspaceID(), tools.ToolAgentID(l.ctx))
	}
	if err != nil {
		return nil, l.storeFailed(err)
	}
	now, _, err := el.siteOf()
	if err != nil {
		return nil, err
	}
	login, err := l.choose(access, all, now)
	if err != nil {
		return nil, err
	}

	to := login.Secret.Recipient
	switch access.LoginUse(l.ctx, login.Reference) {
	case tools.LoginUsable:
	case tools.LoginNotForHelper:
		return nil, l.refuse("the login %q for %s can only be used by the task's own agent, not by a helper, so nothing was typed. "+
			"Report this to the agent that started you; it can sign in itself.", to.Label, to.Site)
	case tools.LoginNotChecked:
		return nil, l.refuse("whether the login %q for %s is approved for this task could not be checked right now, "+
			"so nothing was typed. Try again once. If it fails again, report this.", to.Label, to.Site)
	default:
		return nil, &loginNotApprovedError{
			error: l.refuse("the login %q for %s is not approved for this task, so nothing was typed. "+
				"A person can approve it in the task's Calendar entry under \"Website logins\". Do not try again; report this.", to.Label, to.Site),
			ask: tools.LoginApprovalAsk{Tool: l.tool, Reference: login.Reference, Site: to.Site, Label: to.Label},
		}
	}
	password, err := store.Get(login.Reference)
	if err != nil {
		return nil, l.storeFailed(err)
	}
	// Before the page can repeat it, whether or not its card has done so.
	if masker, ok := access.(LoginMasker); ok {
		masker.MaskLogin(password)
	}
	l.version = &loginVersion{site: to.Site, label: to.Label, username: login.Secret.Username, password: password}
	return l.version, nil
}

// choose picks the login for the site among those of this agent here.
func (l *savedLogin) choose(access LoginAccess, all []credentials.CardInventoryEntry, site string) (credentials.CardInventoryEntry, error) {
	label := l.label
	var here, elsewhere []credentials.CardInventoryEntry
	for _, login := range all {
		if login.Secret.Recipient.Site == site {
			here = append(here, login)
		} else if label == "" || login.Secret.Recipient.Label == label {
			elsewhere = append(elsewhere, login)
		}
	}
	if len(here) == 0 {
		none := l.noneFor(access, site)
		return credentials.CardInventoryEntry{}, l.otherSitesRefusal(access, elsewhere, site, none)
	}
	if label == "" {
		if len(here) == 1 {
			return here[0], nil
		}
		label = usualLoginLabel
	}
	labels := make([]string, len(here))
	for i, login := range here {
		if labels[i] = login.Secret.Recipient.Label; labels[i] == label {
			return login, nil
		}
	}
	slices.Sort(labels)
	return credentials.CardInventoryEntry{}, errors.New(noSuchOption(l.tool, label, labels).ForLLM)
}

func (l *savedLogin) otherSitesRefusal(access LoginAccess, elsewhere []credentials.CardInventoryEntry, site, none string) error {
	var usable []credentials.CardRecipient
	for _, login := range elsewhere {
		if access.LoginUse(l.ctx, login.Reference) == tools.LoginUsable {
			usable = append(usable, login.Secret.Recipient)
		}
	}
	switch len(usable) {
	case 0:
		return l.refuse("%s", none)
	case 1:
		refusal := l.wrongSite(site, usable[0].Site, usable[0].Label)
		return fmt.Errorf("%w %s", refusal, none)
	}
	slices.SortFunc(usable, func(a, b credentials.CardRecipient) int {
		if bySite := cmp.Compare(a.Site, b.Site); bySite != 0 {
			return bySite
		}
		return cmp.Compare(a.Label, b.Label)
	})
	matches := make([]string, len(usable))
	for i, to := range usable {
		matches[i] = fmt.Sprintf("%q for %s", to.Label, to.Site)
	}
	return l.refuse("the open page is %s. Saved logins are for: %s. Nothing was typed. %s",
		site, strings.Join(matches, ", "), none)
}

// noneFor says what the agent can do when no login is stored for the site.
func (l *savedLogin) noneFor(access LoginAccess, site string) string {
	switch {
	case tools.ToolScheduledRun(l.ctx):
		return fmt.Sprintf("no login is saved for %s, and nobody can be asked in this run. "+
			"A person can enter it in a chat with you and approve it in the task's Calendar entry. Do not try again; report this.", site)
	case access.MayAskForLogin(l.ctx):
		return fmt.Sprintf("no login is saved for %s. Ask for it now with request_secret and website %q; "+
			"you go on after the person has answered.", site, site)
	}
	return fmt.Sprintf("no login is saved for %s, and you can't ask for one here. Say so in your answer: "+
		"a person can store it in a chat with this agent, if request_secret is allowed in its settings, "+
		"or an agent that may ask can do this step.", site)
}

func (l *savedLogin) storeFailed(err error) error {
	logger.ErrorCF("browser", "The store for saved logins can't be used", map[string]any{
		"agent_id": tools.ToolAgentID(l.ctx), "workspace_id": l.key.WorkspaceID(), "error": err.Error(),
	})
	return l.refuse("the store for saved logins is not available (%s). Nothing was typed.", storeState(err))
}

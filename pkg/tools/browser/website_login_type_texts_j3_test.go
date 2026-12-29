// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package browser

// website_login_type_texts_j3_test.go — J TESTS 3, the typing pack's
// answer-text half (FR-024 S-024 and S-023). When the agent holds a login
// for ANOTHER site, the answer carries M-41 first and then the none-for-this-
// site message — M-40, M-40b or M-75, by what this run may do — both word
// for word, and nothing was typed. This is the seam that composes that
// answer: savedLogin.choose (site_match.go's rules over the store's login
// list) and savedLogin.noneFor.
//
// The M-templates are the spec's texts (M-40/M-40b/M-41/M-75, and the S-023
// site definition "scheme, host and port, written the way a browser writes a
// page's origin"); every expected value is instantiated HERE from the test's
// own inputs, never from the implementation. The element-level half of the
// typing pack (M-41 on a page that moved, the fill states, the LoginUse
// refusals, the chat-channel refusal, the username typed) needs a real page and
// is not covered here.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The spec's message templates. The %s/%q sites are filled at each test's
// own inputs.
const (
	j3PageNow    = "https://task.example"
	j3Stored     = "https://other.example"
	j3NewLabel   = "Other site"
	j3ToolPrefix = "browser_type: "
	j3M41Format  = "the open page is %s, the login %q is for %s. Nothing was typed."
	j3M40Format  = "no login is saved for %s. Ask for it now with request_secret and website %q; you go on after the person has answered."
	j3M40b       = "no login is saved for %s, and you can't ask for one here. Say so in your answer: a person can store it in a chat with this agent, if request_secret is allowed in its settings, or an agent that may ask can do this step."
	j3M75        = "no login is saved for %s, and nobody can be asked in this run. A person can enter it in a chat with you and approve it in the task's Calendar entry. Do not try again; report this."
)

// j3LoginAccess is the LoginAccess the tools need, stubbed at the process
// edge: the store is never opened by these tests (choose/noneFor read the
// given inventory), only the may-ask policy answer is scripted.
type j3LoginAccess struct{ mayAsk bool }

func (a j3LoginAccess) LoginStore() (*credentials.Store, bool, error) {
	return nil, false, errors.New("j3: the store is not part of this test")
}

func (a j3LoginAccess) LoginUse(context.Context, string) tools.LoginUse { return tools.LoginUsable }

func (a j3LoginAccess) MayAskForLogin(context.Context) bool { return a.mayAsk }

// j3Entry builds one current login entry as the store's inventory carries it.
func j3Entry(ref, site, label string) credentials.CardInventoryEntry {
	return credentials.CardInventoryEntry{
		Reference: ref,
		Selected:  true,
		Secret: credentials.CardSecret{
			Recipient: credentials.CardRecipient{
				Kind:  credentials.KindWebsiteLogin,
				Site:  site,
				Label: label,
				Field: "password",
			},
			Username: "j3-user",
		},
	}
}

// j3Choice runs choose for a typing call on the page at pageNow.
func j3Choice(t *testing.T, ctx context.Context, mayAsk bool, all []credentials.CardInventoryEntry, pageNow string, label string) error {
	t.Helper()
	l := &savedLogin{tool: "browser_type", ctx: ctx, label: label}
	_, err := l.choose(j3LoginAccess{mayAsk: mayAsk}, all, pageNow)
	return err
}

// TestBrowserType_LoginForAnotherSite_AskAllowed_M41ThenM40 — S-024.4: the
// agent holds a login for another site and this run may ask. The answer is
// M-41 and then M-40, both word for word, in that order; nothing was typed.
func TestBrowserType_LoginForAnotherSite_AskAllowed_M41ThenM40(t *testing.T) {
	err := j3Choice(t, context.Background(), true,
		[]credentials.CardInventoryEntry{j3Entry("ref-other", j3Stored, j3NewLabel)},
		j3PageNow, "")
	m41 := fmt.Sprintf(j3M41Format, j3PageNow, j3NewLabel, j3Stored)
	m40 := fmt.Sprintf(j3M40Format, j3PageNow, j3PageNow)
	require.ErrorContains(t, err, m41, "M-41, word for word")
	require.ErrorContains(t, err, m40, "M-40, word for word")
	require.Less(t, strings.Index(err.Error(), m41), strings.Index(err.Error(), m40),
		"M-41 comes before M-40")
	// Every refusal starts with the tool's name: wrongSite
	// speaks through refuse, which puts "browser_type: " in front.
	require.Equal(t, j3ToolPrefix+m41+" "+m40, err.Error(), "the answer is exactly M-41 then M-40")
}

// TestBrowserType_LoginForAnotherSite_AskForbidden_M41ThenM40b — the M-40b
// half of S-024.18: the login is for another site (M-41 first) and this
// agent may not ask at all, so the tail is M-40b, not M-40.
func TestBrowserType_LoginForAnotherSite_AskForbidden_M41ThenM40b(t *testing.T) {
	err := j3Choice(t, context.Background(), false,
		[]credentials.CardInventoryEntry{j3Entry("ref-other", j3Stored, j3NewLabel)},
		j3PageNow, "")
	m41 := fmt.Sprintf(j3M41Format, j3PageNow, j3NewLabel, j3Stored)
	m40b := fmt.Sprintf(j3M40b, j3PageNow)
	require.ErrorContains(t, err, m41, "M-41, word for word")
	require.ErrorContains(t, err, m40b, "M-40b, word for word")
	// The wrong-site sentence speaks through refuse, so the tool's name is
	// in front.
	require.Equal(t, j3ToolPrefix+m41+" "+m40b, err.Error(), "the answer is exactly M-41 then M-40b")
}

// TestBrowserType_TaskRun_NobodyToAsk_M41ThenM75 — the M-75 half: the same
// wrong-site refusal (M-41 first) inside a task run nobody can answer, so
// the tail is M-75, whose last sentence is "Do not try again; report this."
func TestBrowserType_TaskRun_NobodyToAsk_M41ThenM75(t *testing.T) {
	ctx := tools.WithScheduledRun(context.Background(), true)
	err := j3Choice(t, ctx, true,
		[]credentials.CardInventoryEntry{j3Entry("ref-other", j3Stored, j3NewLabel)},
		j3PageNow, "")
	m41 := fmt.Sprintf(j3M41Format, j3PageNow, j3NewLabel, j3Stored)
	m75 := fmt.Sprintf(j3M75, j3PageNow)
	require.ErrorContains(t, err, m41, "M-41, word for word")
	require.ErrorContains(t, err, m75, "M-75, word for word")
	// The wrong-site sentence speaks through refuse, so the tool's name is
	// in front.
	require.Equal(t, j3ToolPrefix+m41+" "+m75, err.Error(), "the answer is exactly M-41 then M-75")
}

// TestBrowserType_NoLoginAtAll_M40Only — no login anywhere: there is no
// M-41 (nothing is "for" another site), the answer is M-40 alone under the
// tool's own name.
func TestBrowserType_NoLoginAtAll_M40Only(t *testing.T) {
	err := j3Choice(t, context.Background(), true, nil, j3PageNow, "")
	require.ErrorContains(t, err, fmt.Sprintf(j3M40Format, j3PageNow, j3PageNow), "M-40, word for word")
	require.NotContains(t, err.Error(), "Nothing was typed",
		"with no login at all there is no M-41 part")
	require.Equal(t, "browser_type: "+fmt.Sprintf(j3M40Format, j3PageNow, j3PageNow), err.Error())
}

// TestBrowserType_LoginForTheSite_LabelPicksIt — a label names one of the
// site's logins; the empty label takes the only one (or "Main account").
func TestBrowserType_LoginForTheSite_LabelPicksIt(t *testing.T) {
	l := &savedLogin{tool: "browser_type", ctx: context.Background(), label: "Work account"}
	main := j3Entry("ref-main", j3PageNow, "Main account")
	work := j3Entry("ref-work", j3PageNow, "Work account")
	got, err := l.choose(j3LoginAccess{mayAsk: true}, []credentials.CardInventoryEntry{main, work}, j3PageNow)
	require.NoError(t, err, "the label names one of the site's logins")
	require.Equal(t, "ref-work", got.Reference, "the named login is the one typed")

	single := &savedLogin{tool: "browser_type", ctx: context.Background()}
	got, err = single.choose(j3LoginAccess{mayAsk: true}, []credentials.CardInventoryEntry{main}, j3PageNow)
	require.NoError(t, err, "no label takes the site's only login")
	require.Equal(t, "ref-main", got.Reference)
}

// TestBrowserType_NoLoginWithThatLabel_NamesWhatExists — a label that none
// of the site's logins carries is refused by name, and the refusal lists the
// labels that do exist.
func TestBrowserType_NoLoginWithThatLabel_NamesWhatExists(t *testing.T) {
	l := &savedLogin{tool: "browser_type", ctx: context.Background(), label: "No such login"}
	_, err := l.choose(j3LoginAccess{mayAsk: true}, []credentials.CardInventoryEntry{
		j3Entry("ref-main", j3PageNow, "Main account"),
		j3Entry("ref-work", j3PageNow, "Work account"),
	}, j3PageNow)
	require.Error(t, err)
	require.ErrorContains(t, err, "No such login", "the wanted label is named")
	require.ErrorContains(t, err, "Main account", "an existing label is offered")
	require.ErrorContains(t, err, "Work account", "the other existing label is offered")
}

// TestSiteMatch_CookieReaches — S-023's cookie rules: a cookie goes to its
// exact host; a dot-domain is shared with the host's sub-sites; ports don't
// count.
func TestSiteMatch_CookieReaches(t *testing.T) {
	cases := []struct {
		site, domain string
		want         bool
	}{
		{"https://shop.example", "shop.example", true},
		{"https://app.shop.example", ".shop.example", true},
		{"https://shop.example", ".shop.example", true},
		{"https://evil.example", ".shop.example", false},
		{"https://app.shop.example", "other.shop.example", false},
		{"https://shop.example:8443", "shop.example", true},
	}
	for _, c := range cases {
		require.Equal(t, c.want, cookieReaches(c.site, c.domain),
			"cookie domain %q against page %q", c.domain, c.site)
	}
}

// TestSiteMatch_AsSite — the page's site is its origin: scheme, host and the
// port when it is not the usual one; a page that belongs to no website is
// named, not matched (S-023).
func TestSiteMatch_AsSite(t *testing.T) {
	cases := []struct {
		address, want string
		wantOK        bool
	}{
		{"https://shop.example:8443/cart", "https://shop.example:8443", true},
		{"https://shop.example:443/cart", "https://shop.example", true},
		{"http://shop.example", "http://shop.example", true},
		{"about:blank", "about:blank", false},
		{"not a url", "not a url", false},
		{"https://user@shop.example/", "https://user@shop.example/", false},
	}
	for _, c := range cases {
		site, ok := asSite(c.address)
		require.Equal(t, c.wantOK, ok, "asSite(%q) ok", c.address)
		require.Equal(t, c.want, site, "asSite(%q) site", c.address)
	}
}

// TestBrowserType_NoLoginAndNoAsk_M40b — S-024.18's pure half: no login is
// saved and this agent may not ask at all (no request_secret permission), so
// the answer is M-40b alone, word for word.
func TestBrowserType_NoLoginAndNoAsk_M40b(t *testing.T) {
	err := j3Choice(t, context.Background(), false, nil, j3PageNow, "")
	require.ErrorContains(t, err, fmt.Sprintf(j3M40b, j3PageNow), "M-40b, word for word")
	require.Equal(t, "browser_type: "+fmt.Sprintf(j3M40b, j3PageNow), err.Error(),
		"M-40b alone: no M-41 (no login held) and no M-40 (may not ask)")
}

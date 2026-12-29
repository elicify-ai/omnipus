package browser

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

type refusalLoginAccess struct {
	j3LoginAccess
	unapproved map[string]bool
}

func (a refusalLoginAccess) LoginUse(_ context.Context, ref string) tools.LoginUse {
	if a.unapproved[ref] {
		return tools.LoginNotApproved
	}
	return tools.LoginUsable
}

// S-024.29: wrong-site login choices in chat, with the M-40 ending.
func TestBrowserType_RefusesWithUsableSavedLogins(t *testing.T) {
	const now = "http://localhost:8201"
	const wrongPage = `the open page is http://localhost:8201`
	const noLogin = `no login is saved for http://localhost:8201. Ask for it now with request_secret and website "http://localhost:8201"; you go on after the person has answered.`
	const bothMain = wrongPage + `. Saved logins are for: "Main account" for http://localhost:8200, "Main account" for http://localhost:8202. Nothing was typed. ` + noLogin
	const firstMain = wrongPage + `, the login "Main account" is for http://localhost:8200. Nothing was typed. ` + noLogin
	const secondWork = wrongPage + `, the login "Work account" is for http://localhost:8202. Nothing was typed. ` + noLogin

	first := j3Entry("first", "http://localhost:8200", "Main account")
	second := j3Entry("second", "http://localhost:8202", "Main account")
	work := j3Entry("work", "http://localhost:8202", "Work account")
	for _, tc := range []struct {
		name       string
		all        []credentials.CardInventoryEntry
		label      string
		unapproved map[string]bool
		want       string
	}{
		{name: "same name", all: []credentials.CardInventoryEntry{first, second}, label: "Main account", want: bothMain},
		{name: "reversed order", all: []credentials.CardInventoryEntry{second, first}, label: "Main account", want: bothMain},
		{name: "different names", all: []credentials.CardInventoryEntry{work, first}, want: wrongPage + `. Saved logins are for: "Main account" for http://localhost:8200, "Work account" for http://localhost:8202. Nothing was typed. ` + noLogin},
		{name: "only the requested name", all: []credentials.CardInventoryEntry{first, work}, label: "Work account", want: secondWork},
		{name: "one login", all: []credentials.CardInventoryEntry{first}, want: firstMain},
		{name: "only the approved login", all: []credentials.CardInventoryEntry{second, first}, unapproved: map[string]bool{"second": true}, want: firstMain},
		{name: "none approved", all: []credentials.CardInventoryEntry{first, second}, unapproved: map[string]bool{"first": true, "second": true}, want: noLogin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := &savedLogin{tool: "browser_type", ctx: context.Background(), label: tc.label}
			access := refusalLoginAccess{j3LoginAccess{mayAsk: true}, tc.unapproved}
			got, err := l.choose(access, tc.all, now)
			require.EqualError(t, err, "browser_type: "+tc.want)
			require.Empty(t, got)
		})
	}
}

// S-024.29: multiple approved alternatives in a scheduled run keep the list,
// but the refusal ends with Calendar guidance (M-75), not a chat request.
func TestBrowserType_TaskRun_ListsUsableSavedLoginsThenM75(t *testing.T) {
	const now = "http://localhost:8201"
	ctx := tools.WithAutoDenyAsk(context.Background(), true)
	login := &savedLogin{tool: "browser_type", ctx: ctx}
	all := []credentials.CardInventoryEntry{
		j3Entry("work", "http://localhost:8202", "Work account"),
		j3Entry("main", "http://localhost:8200", "Main account"),
	}

	got, err := login.choose(j3LoginAccess{mayAsk: true}, all, now)
	const m41 = `the open page is http://localhost:8201. Saved logins are for: "Main account" for http://localhost:8200, "Work account" for http://localhost:8202. Nothing was typed.`
	require.EqualError(t, err, "browser_type: "+m41+" "+fmt.Sprintf(j3M75, now))
	require.Empty(t, got, "neither login is usable on the open site")
}

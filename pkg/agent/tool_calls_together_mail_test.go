package agent

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/email"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// #2486 B11: the scheduling inventory must include the mail tools that the
// target agent can actually reach, not only the names used by tool policy.
func TestBuiltinToolExecutionOrder_ConfiguredMailBindsTransport(t *testing.T) {
	const agentID = "b11-mail-agent"
	const passwordRef = "B11_CONFIGURED_MAILBOX_PASSWORD"
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv(passwordRef, "fixture-only")
	mailbox := config.MailboxConfig{
		Enabled:     true,
		WorkspaceID: testHarnessWorkspaceMembershipID,
		IMAPHost:    "imap.b11.invalid",
		IMAPPort:    1993,
		SMTPHost:    "smtp.b11.invalid",
		SMTPPort:    1465,
		Username:    "b11-mailbox@example.invalid",
		PasswordRef: passwordRef,
	}
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:         filepath.Join(home, "agents"),
				DefaultModel: config.DefaultModel{Model: "test-model"},
			},
			List: []config.AgentConfig{{ID: agentID, Name: "B11 Mail Agent", Type: config.AgentTypeCustom}},
		},
		Mailboxes: config.MailboxesConfig{agentID: {mailbox.WorkspaceID: mailbox}},
	}
	mb := bus.NewMessageBus()
	t.Cleanup(mb.Close)
	loop := mustNewAgentLoop(t, cfg, mb, &mockProvider{})
	t.Cleanup(loop.Close)
	owner, found := loop.GetRegistry().GetAgent(agentID)
	require.True(t, found, "configured mailbox owner %q is not registered", agentID)
	require.NotNil(t, owner.Tools, "configured mailbox owner %q has no tool registry", agentID)

	order := tools.ToolExecutionOrderTable()
	// Expected names and classes come from the spec's Built-in decisions and
	// Later sections, not from either registration API.
	for _, tc := range []struct {
		name string
		want tools.ToolExecutionOrder
	}{
		{"read_inbox", tools.ToolTogether},
		{"search_email", tools.ToolTogether},
		{"list_email_attachments", tools.ToolTogether},
		{"read_email_attachment", tools.ToolTogether},
		{"read_message", tools.ToolOrdered},
		{"send_email", tools.ToolOrdered},
		{"reply", tools.ToolOrdered},
		{"create_email_draft", tools.ToolOrdered},
		{"download_email_attachment", tools.ToolOrdered},
	} {
		t.Run(tc.name, func(t *testing.T) {
			registered, found := owner.Tools.Get(tc.name)
			require.True(t, found, "B11: %s is not registered for mailbox owner %q", tc.name, agentID)
			assertB11ConfiguredMailBinding(t, registered, mailbox)
			got, listed := order[tc.name]
			require.True(t, listed, "B11: %s has no explicit scheduling table entry", tc.name)
			require.Equal(t, tc.want, got, "B11: wrong scheduling class for %s", tc.name)
		})
	}
	for _, name := range []string{"connect_mailbox", "read_conversation", "list_mailboxes"} {
		if _, present := order[name]; present {
			t.Errorf("B11: policy-only name %q is in the scheduling table", name)
		}
		if _, registered := owner.Tools.GetIncludingHidden(name); registered {
			t.Errorf("B11: policy-only name %q is registered on mailbox owner %q", name, agentID)
		}
	}
}

func assertB11ConfiguredMailBinding(t *testing.T, tool tools.Tool, want config.MailboxConfig) {
	t.Helper()
	// This is a wiring assertion: read the actual private binding without
	// changing production visibility, constructing a fake, or dialing mail.
	v := reflect.ValueOf(tool)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		t.Fatalf("B11: registered tool %T does not hold a mailbox binding", tool)
	}
	transports := v.Elem().FieldByName("tps")
	if !transports.IsValid() || transports.Type() != reflect.TypeOf(tools.EmailTransports(nil)) {
		t.Fatalf("B11: registered tool %T does not hold workspace mail transports", tool)
	}
	binding := transports.MapIndex(reflect.ValueOf(want.WorkspaceID))
	if !binding.IsValid() || binding.IsNil() {
		t.Fatalf("B11: registered tool %T has no transport for workspace %q", tool, want.WorkspaceID)
	}
	require.Equal(t, 1, transports.Len(), "B11: the tool must bind only the configured workspace")
	client := binding.Elem()
	if client.Type() != reflect.TypeOf((*email.Client)(nil)) || client.IsNil() {
		t.Fatalf("B11: workspace %q for tool %T holds %v, want a non-nil real mail client", want.WorkspaceID, tool, client.Type())
	}
	account := client.Elem().FieldByName("acct")
	if !account.IsValid() || account.Type() != reflect.TypeOf(email.Account{}) {
		t.Fatal("B11: the bound mail client does not hold an account")
	}
	require.Equal(t, want.IMAPHost, account.FieldByName("IMAPHost").String(), "B11: bound the wrong IMAP host")
	require.Equal(t, want.IMAPPort, int(account.FieldByName("IMAPPort").Int()), "B11: bound the wrong IMAP port")
	require.Equal(t, want.SMTPHost, account.FieldByName("SMTPHost").String(), "B11: bound the wrong SMTP host")
	require.Equal(t, want.SMTPPort, int(account.FieldByName("SMTPPort").Int()), "B11: bound the wrong SMTP port")
	require.Equal(t, want.Username, account.FieldByName("Username").String(), "B11: bound the wrong mailbox account")
}

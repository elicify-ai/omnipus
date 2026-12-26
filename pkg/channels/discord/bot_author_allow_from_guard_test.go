package discord

// Guard tests for #2183 — these PASS on the current code by design and pin
// today's behaviour for the security review, because the decided fix shape
// (decisions/2026-12-10-ca-2183-discord-save-fix.md, item 3) states: no change
// to how bot messages are treated.
//
// Oracles (none read off the implementation):
//   - docs/connectors.md, "Allow From": the list of senders the agent
//     answers. No sender type is excluded anywhere in the docs, so a bot
//     author whose id is listed is answered exactly like a listed person.
//   - docs/connectors.md, the "Ignored … Latest:" line: senders not on the
//     allowed list are counted and their ids recorded, bot or person.
//   - pkg/channels/discord/discord.go::DiscordChannel.handleMessage has no
//     author-type check (the #2183 investigation's finding these guards
//     protect): the only author-based drop is the bot's OWN messages.

import (
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Fresh synthetic ids; the ghost fixture's block owns 700…0001–0007 and the
// ghost tests use 700…0009. Guild and unlisted-bot ids stay outside both.
const (
	botAuthorGuildID  = "700000000000000008"
	botAuthorDeniedID = "700000000000000010"
)

// botAuthorGuildMessage builds a guild message from a bot author that directly
// mentions the connection's own bot user — the PM-bot shape from issue #2183.
func botAuthorGuildMessage(id, authorID string) *discordgo.MessageCreate {
	return &discordgo.MessageCreate{Message: &discordgo.Message{
		ID:        id,
		ChannelID: ghostChatID,
		GuildID:   botAuthorGuildID,
		Author:    &discordgo.User{ID: authorID, Username: "pm-bot", Bot: true},
		Content:   "<@" + ghostBotID + "> please run the nightly sync",
		Mentions:  []*discordgo.User{{ID: ghostBotID, Username: "test-bot", Bot: true}},
	}}
}

func TestDiscordHandleMessage_BotAuthorOnAllowFrom_IsDelivered(t *testing.T) {
	ctx := ghostTestContext(t)
	fixture := newGhostDiscordFixture(t, ctx)
	fixture.start(t, ctx)
	beforeCount, _ := fixture.adapter.RejectedSenders()
	require.Equal(t, 0, beforeCount, "instrument: a fresh adapter recorded no rejections")

	// ghostAllowedID is the fixture's single Allow From id; the author is that
	// listed id carrying Bot:true — a listed bot must be treated like a
	// listed person.
	fixture.adapter.handleMessage(fixture.adapter.session,
		botAuthorGuildMessage("bot-author-guard-1", ghostAllowedID))

	message := ghostReceive(t, ctx, fixture.bus.InboundChan())
	assert.Equal(t, "discord", message.Channel, "the connection publishes under its platform name")
	assert.Equal(t, "bot-author-guard-1", message.MessageID)
	assert.Equal(t, ghostChatID, message.ChatID)
	assert.Equal(t, ghostAllowedID, message.Sender.PlatformID,
		"the listed bot author is delivered by its id, exactly like a listed person")
	assert.Equal(t, "discord:"+ghostAllowedID, message.Sender.CanonicalID)
	// The guard's oracle is delivery with the right sender; the mention-stripped
	// exact wording belongs to the group-trigger tests, not to bot treatment.
	assert.Contains(t, message.Content, "please run the nightly sync",
		"the message payload reaches the bus with the bot author's request")
	count, recent := fixture.adapter.RejectedSenders()
	assert.Equal(t, 0, count, "a listed bot author is never a rejected sender")
	assert.Empty(t, recent, "nothing is recorded in the Ignored line")
}

func TestDiscordHandleMessage_BotAuthorNotOnAllowFrom_IsRejected(t *testing.T) {
	ctx := ghostTestContext(t)
	fixture := newGhostDiscordFixture(t, ctx)
	fixture.start(t, ctx)

	// botAuthorDeniedID is not on the fixture's Allow From list; carrying
	// Bot:true must not admit an unlisted author.
	fixture.adapter.handleMessage(fixture.adapter.session,
		botAuthorGuildMessage("bot-author-guard-2", botAuthorDeniedID))

	select {
	case message := <-fixture.bus.InboundChan():
		assert.Fail(t, "an unlisted bot author reaches nobody",
			"received message %q from %q", message.MessageID, message.Sender.PlatformID)
	default:
	}
	count, recent := fixture.adapter.RejectedSenders()
	require.Equal(t, 1, count, "the unlisted bot author counts in the Ignored line")
	require.Equal(t, []string{"discord:" + botAuthorDeniedID}, recent,
		"the unlisted bot author's canonical id is recorded for the Configure panel")
}

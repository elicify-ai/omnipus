package notifications

// SCRATCH DRAFT ONLY. Intended primary: pkg/notifications/goal_pause_b1_store_contract_test.go.
// Existing generic store control; NOT proof boot installs the B1 producer.
import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGoalPauseB1StoreContract(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "notifications")
	store := NewStore(dir)
	input := Notification{Recipient: "b1-owner", Type: "goal_paused", Title: "Goal paused in fixture chat", Body: "blocked", Severity: "warning", CoalesceKey: "goal_paused:b1-goal", SessionID: "b1-session", AgentID: "b1-agent"}
	first, err := store.Create(input)
	require.NoError(t, err)
	require.NotEmpty(t, first.ID)
	repeated, err := store.Create(input)
	require.NoError(t, err)
	assert.Equal(t, first.ID, repeated.ID)
	rows, err := NewStore(dir).ListForUser(input.Recipient)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, input.CoalesceKey, rows[0].CoalesceKey)
	assert.Equal(t, input.SessionID, rows[0].SessionID)
	assert.Equal(t, "goal_paused", rows[0].Type)
	unread, err := store.UnreadCount(input.Recipient)
	require.NoError(t, err)
	assert.Equal(t, 1, unread)
	other := input
	other.Recipient = "b1-other"
	otherStored, err := store.Create(other)
	require.NoError(t, err)
	assert.NotEqual(t, first.ID, otherStored.ID)
	require.NoError(t, store.MarkRead(input.Recipient, first.ID))
	// §8.3: a later pause coalesces onto the UNRESOLVED entry in place and
	// the update keeps the read state; only a resolve frees the coalesce key
	// for a new row (the frozen spec supersedes this draft's old
	// "may create a new item after read" reading).
	later, err := store.Create(input)
	require.NoError(t, err)
	assert.Equal(t, first.ID, later.ID, "§8.3: a later pause updates the unresolved entry in place")
	rows, err = NewStore(dir).ListForUser(input.Recipient)
	require.NoError(t, err)
	require.Len(t, rows, 1, "§8.3: the refresh updates in place — still one entry")
	assert.True(t, rows[0].Read, "§8.3: updated keeps the read state")
	unreadAfter, err := store.UnreadCount(input.Recipient)
	require.NoError(t, err)
	assert.Equal(t, 0, unreadAfter, "§8.3: the refreshed entry stays read")
	otherRows, err := store.ListForUser(other.Recipient)
	require.NoError(t, err)
	require.Len(t, otherRows, 1)
	assert.False(t, otherRows[0].Read)
}

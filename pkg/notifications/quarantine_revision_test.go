// quarantine_revision_test.go — brief-15 RED for gate round-1 finding B3
// (§8.4.1 monotonic revision; floor B open tabs): after a corrupt
// notifications file is quarantined, the next List returns a revision
// STRICTLY GREATER than any revision previously returned for that recipient.
//
// Oracle (notifications spec, frozen at 8c23aef87):
//   - §8.4.1: "The server keeps one monotonic counter per recipient, the
//     store revision" — monotonic per recipient, without a quarantine
//     exception.
//   - §7.1 NotificationList: "`revision` is the store revision at the moment
//     the snapshot was read".
//   - §8.4.3, floor B: "a tab ignores a list whose `revision` is lower than
//     the newest revision it has already applied" — a recovered store that
//     restarts at 0 is ignored by every open tab until the counter crawls
//     back over everything already published, so the recovered document must
//     begin ABOVE anything previously returned.
//
// The fix's mechanism (e.g. time-based) is the backend owner's choice; the
// test pins only the observable ordering.
package notifications

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestQuarantinedRecipient_NextListRevisionAboveEverythingPublished_B3(t *testing.T) {
	store := NewStore(t.TempDir())
	const user = "dana"

	// Publish a few changes; each saved change increments the store revision
	// (§8.4.1), and every List returns the revision as it stood at the read.
	maxSeen := int64(0)
	for i := 0; i < 3; i++ {
		_, err := store.Create(Notification{
			Recipient:   user,
			Type:        TypeScheduleFailed,
			Title:       fmt.Sprintf(`Scheduled task "Nightly report" failed %d`, i),
			Severity:    SeverityError,
			CoalesceKey: fmt.Sprintf("schedule:job-%d", i),
		})
		require.NoError(t, err, "setup: create entry %d", i)
		_, rev, err := store.List(user)
		require.NoError(t, err)
		require.Greater(t, rev, maxSeen,
			"setup sanity: §8.4.1's counter is monotonic while the file is healthy")
		maxSeen = rev
	}
	require.GreaterOrEqual(t, maxSeen, int64(3), "setup: three saved changes published revisions")

	// Corrupt the recipient's file on disk (§15.2's name: the lowercase hex
	// SHA-256 of the exact username bytes).
	sum := sha256.Sum256([]byte(user))
	file := filepath.Join(store.Dir(), "u_"+hex.EncodeToString(sum[:])+".json")
	require.FileExists(t, file, "setup: the recipient file exists at its §15.2 name")
	require.NoError(t, os.WriteFile(file, []byte("{not json at all"), 0o600),
		"setup: the file is corrupted")

	// The next List quarantines the file and reads the recovered store. Its
	// revision must be strictly above everything already published: an open
	// tab holding floor maxSeen must accept this list (floor B).
	items, recovered, err := store.List(user)
	require.NoError(t, err, "§8.2/§8.3: the corrupt file is quarantined, never a read failure")
	assert.Empty(t, items, "the recovered document starts with no entries")
	require.FileExists(t, quarantineTargetOf(t, store.Dir(), file),
		"§8.5: the corrupt file was quarantined, not silently overwritten")

	require.Greater(t, recovered, maxSeen,
		"§8.4.1 + §8.4.3 floor B: the recovered store's revision is strictly greater than any revision previously returned for the recipient (B3: it restarted at %d)", recovered)

	// Monotonicity continues from the recovered revision: the next saved
	// change publishes above it, not from zero.
	_, err = store.Create(Notification{
		Recipient:   user,
		Type:        TypeScheduleFailed,
		Title:       `Scheduled task "Nightly report" failed after recovery`,
		Severity:    SeverityError,
		CoalesceKey: "schedule:job-after",
	})
	require.NoError(t, err)
	_, after, err := store.List(user)
	require.NoError(t, err)
	require.Greater(t, after, recovered,
		"§8.4.1: the counter keeps climbing monotonically after recovery")
}

// quarantineTargetOf finds the .corrupt-<unixnano> sibling the quarantine
// renamed the bad file to (exactly one must exist).
func quarantineTargetOf(t *testing.T, dir, orig string) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, filepath.Base(orig)+".corrupt-*"))
	require.NoError(t, err)
	if len(matches) != 1 {
		return filepath.Join(dir, fmt.Sprintf("expected-exactly-one-corrupt-sibling-got-%d (%s)",
			len(matches), strings.Join(matches, ", ")))
	}
	return matches[0]
}

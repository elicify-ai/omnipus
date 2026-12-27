// A proof-only executable: appends made-up entries, given as JSON lines, to a
// saved chat through the product's own appender. Missing ids, times and the
// agent are filled in.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run reads the entries from standard input: seed <sessions root> <session id>.
func run() error {
	if len(os.Args) != 3 {
		return errors.New("usage: seed <sessions root> <session id> < entries.jsonl")
	}
	store, err := session.NewUnifiedStore(os.Args[1])
	if err != nil {
		return err
	}
	id := os.Args[2]
	meta, err := store.GetMeta(id)
	if err != nil {
		return err
	}
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	in := json.NewDecoder(os.Stdin)
	n := 0
	for ; ; n++ {
		var entry session.TranscriptEntry
		if err := in.Decode(&entry); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return fmt.Errorf("entry %d: %w", n, err)
		}
		if entry.ID == "" {
			entry.ID = fmt.Sprintf("made-up-%06d", n)
		}
		entry.AgentID, entry.ViewMembership = meta.AgentID, session.ViewMembershipChat
		entry.Timestamp = at.Add(time.Duration(n) * time.Second)
		if entry.HelperEvent != nil {
			entry.HelperEvent.CreatedAt = entry.Timestamp
		}
		if _, err := store.AppendTranscriptAddressed(id, entry); err != nil {
			return fmt.Errorf("append entry %d: %w", n, err)
		}
	}
	fmt.Printf("%d entries written\n", n)
	return store.Close()
}

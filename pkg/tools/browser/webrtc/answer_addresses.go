package webrtc

import (
	"context"
	"sync"
	"time"

	pion "github.com/pion/webrtc/v4"
)

// firstAddressWait is how long an answer to a viewer or input offer still
// waits for further addresses once the server has its first own one. The
// server's own addresses are found within milliseconds; the outside address
// comes from the address server (STUN), which pion asks once and waits 5s
// for, after a name lookup that has no limit of its own. A reachable address
// server answers well inside this wait, so its address is in the answer; an
// unreachable one, or a lookup that hangs, no longer holds the answer back.
//
// The panel has the same rule for its offer (src/lib/browserWebRTC.ts,
// FIRST_ADDRESS_WAIT_MS). Its second half, "wait for the relay's address",
// has no counterpart here: buildPeerConnection hands the server's connection a
// STUN URL only, never a relay, so there is no relay address to wait for.
const firstAddressWait = time.Second

// ownAddress reports the first address the server found for a connection.
type ownAddress struct {
	once  sync.Once
	found chan struct{}
}

func newOwnAddress() *ownAddress {
	return &ownAddress{found: make(chan struct{})}
}

// note takes a connection's address events. The nil event that ends the
// search is not an address.
func (o *ownAddress) note(candidate *pion.ICECandidate) {
	if candidate != nil {
		o.once.Do(func() { close(o.found) })
	}
}

// answerWaitEnd says why the wait for an answer's addresses ended.
type answerWaitEnd int

const (
	// answerSearchOver: the address search is complete.
	answerSearchOver answerWaitEnd = iota
	// answerFirstAddressWaitOver: firstAddressWait has passed since the first
	// own address, and the search still runs.
	answerFirstAddressWaitOver
	// answerSearchLimit: limit has passed, with or without an address.
	answerSearchLimit
	answerCallerEnded
	answerPeerEnded
)

// waitForAnswerAddresses waits until an answer may be sent: the search is
// over, firstAddressWait has passed since the first own address, or limit has
// passed. Addresses found after that never reach the other side (one answer,
// no later address messages). A nil first leaves only the search and limit.
func waitForAnswerAddresses(ctx, peerCtx context.Context, gathered, first <-chan struct{}, limit time.Duration) answerWaitEnd {
	limitTimer := time.NewTimer(limit)
	defer limitTimer.Stop()
	var firstAddressTimer *time.Timer
	var firstAddressWaitOver <-chan time.Time
	defer func() {
		if firstAddressTimer != nil {
			firstAddressTimer.Stop()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return answerCallerEnded
		case <-peerCtx.Done():
			return answerPeerEnded
		case <-gathered:
			return answerSearchOver
		case <-first:
			first = nil
			firstAddressTimer = time.NewTimer(firstAddressWait)
			firstAddressWaitOver = firstAddressTimer.C
		case <-firstAddressWaitOver:
			return answerFirstAddressWaitOver
		case <-limitTimer.C:
			return answerSearchLimit
		}
	}
}

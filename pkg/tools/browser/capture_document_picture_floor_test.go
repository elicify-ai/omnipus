package browser

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// floorRelay is an adapterRelay that also answers the relay capability the
// capture reads at a document proof: the last picture forwarded so far by the
// current feed.
type floorRelay struct {
	*adapterRelay
	mu         sync.Mutex
	generation uint64
	target     string
	timestamp  uint32
	current    bool
	reads      int
	onRead     func()
}

func (r *floorRelay) CurrentVideoBoundary() (uint64, string, uint32, bool) {
	r.mu.Lock()
	generation, target, timestamp, current := r.generation, r.target, r.timestamp, r.current
	r.reads++
	hook := r.onRead
	r.mu.Unlock()
	if hook != nil {
		hook()
	}
	return generation, target, timestamp, current
}

func (r *floorRelay) setLastPicture(generation uint64, target string, timestamp uint32) {
	r.mu.Lock()
	r.generation, r.target, r.timestamp, r.current = generation, target, timestamp, true
	r.mu.Unlock()
}

func (r *floorRelay) forgetLastPicture() {
	r.mu.Lock()
	r.current = false
	r.mu.Unlock()
}

func (r *floorRelay) readCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reads
}

func (r *floorRelay) setOnRead(hook func()) {
	r.mu.Lock()
	r.onRead = hook
	r.mu.Unlock()
}

// floorFixture starts a ready first page (generation 1, picture time 100) with
// a bound, authenticated ingest socket.
func floorFixture(t *testing.T) (*CaptureSession, *floorRelay, uint64) {
	t.Helper()
	r := &floorRelay{adapterRelay: &adapterRelay{nextToken: 40}}
	var starts int32
	cs, err := NewCaptureSessionWithDeps(nil, "floor", r, fakeEncoderStarter(&starts, nil), nil)
	require.NoError(t, err)
	t.Cleanup(cs.Stop)
	_, err = cs.BeginFrameTransition("page-a", 800, 600, 1)
	require.NoError(t, err)
	epoch := recoveryBind(t, cs, r.adapterRelay)
	require.True(t, cs.CommitFrameBoundary(1, "page-a", 100))
	return cs, r, epoch
}

// provenDocument runs one page change and the encoder's new feed offer for
// the measured generation. It does not commit the new feed's first picture.
func provenDocument(t *testing.T, cs *CaptureSession, epoch, offerID uint64) CaptureFrameState {
	t.Helper()
	token, err := cs.beginDocumentTransition("page-a")
	require.NoError(t, err)
	measured, err := cs.completeDocumentTransition(token, 1024, 768, 1)
	require.NoError(t, err)
	answer, err := cs.HandleIngestOfferForBinding(context.Background(), epoch, offerID, "sdp", measured.Generation, "page-a")
	require.NoError(t, err)
	require.NotEmpty(t, answer)
	return measured
}

// TestDocumentPictureFloorAnnouncesLastPicturePlusOneAtProof: the mark
// announced to viewers after a page change is the picture after the last one
// sent when the new page was proven painted, never earlier.
func TestDocumentPictureFloorAnnouncesLastPicturePlusOneAtProof(t *testing.T) {
	cs, r, epoch := floorFixture(t)
	r.setLastPicture(1, "page-a", 100)
	token, err := cs.beginDocumentTransition("page-a")
	require.NoError(t, err)
	// An old-page picture is forwarded after the page change starts and before
	// its proof; the mark must be the picture after that last one.
	r.setLastPicture(1, "page-a", 140)
	pending := cs.FrameState()
	assert.False(t, pending.Ready, "input stays closed while the page change is pending")
	measured, err := cs.completeDocumentTransition(token, 1024, 768, 1)
	require.NoError(t, err)
	require.Equal(t, uint64(3), measured.Generation)
	assert.False(t, measured.Ready, "the proof alone announces no picture")
	_, err = cs.HandleIngestOfferForBinding(context.Background(), epoch, 1, "sdp", measured.Generation, "page-a")
	require.NoError(t, err)
	assert.False(t, cs.FrameState().Ready, "the new feed's first picture has not been committed yet")
	require.True(t, cs.CommitFrameBoundary(measured.Generation, "page-a", 200))
	state := cs.FrameState()
	assert.Equal(t, uint32(141), state.Timestamp, "announced picture time is the last picture at proof plus one")
	assert.True(t, state.Ready)
	assert.Equal(t, 1, r.readCount(), "the last picture is read once at proof")
}

func TestDocumentPictureFloorWrapsTheAnnouncedTimestamp(t *testing.T) {
	for _, tc := range []struct {
		name            string
		lastPicture     uint32
		firstNewPicture uint32
		wantMark        uint32
	}{
		{"last picture before the top", 0xfffffffe, 20, 0xffffffff},
		{"last picture at the top wraps to zero", 0xffffffff, 20, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs, r, epoch := floorFixture(t)
			r.setLastPicture(1, "page-a", tc.lastPicture)
			measured := provenDocument(t, cs, epoch, 1)
			require.True(t, cs.CommitFrameBoundary(measured.Generation, "page-a", tc.firstNewPicture))
			assert.Equal(t, tc.wantMark, cs.FrameState().Timestamp)
		})
	}
}

// The mark is never later than the new feed's own first picture (today's
// value): the floor applies only when that picture is strictly after the last
// old-page picture in 32-bit serial order.
func TestDocumentPictureFloorIsNeverLaterThanTheFirstNewPicture(t *testing.T) {
	for _, tc := range []struct {
		name            string
		lastPicture     uint32
		firstNewPicture uint32
	}{
		{"first new picture equals the last old picture", 140, 140},
		{"first new picture equals the mark", 140, 141},
		{"first new picture is before the last old picture in serial order", 1000, 500},
		{"last old picture at the top and first new picture zero", 0xffffffff, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs, r, epoch := floorFixture(t)
			r.setLastPicture(1, "page-a", tc.lastPicture)
			measured := provenDocument(t, cs, epoch, 1)
			require.True(t, cs.CommitFrameBoundary(measured.Generation, "page-a", tc.firstNewPicture))
			assert.Equal(t, tc.firstNewPicture, cs.FrameState().Timestamp, "never later than the new feed's own first picture")
		})
	}
}

// rtpAtOrAfter is the panel's rule (browserFrameGate.ts::rtpAtOrAfter); the
// server's frame commit uses the same half-range serial comparison, as
// int32(timestamp - current) < 0 refused and >= 0 accepted.
func rtpAtOrAfter(timestamp, marker uint32) bool {
	return timestamp-marker < 0x80000000
}

// A click with the time of the old page's last picture never reaches the new
// page: it is before the announced mark under the comparison the server and
// panel share.
func TestDocumentPictureFloorRefusesAClickAtTheOldPagesLastPicture(t *testing.T) {
	for _, tc := range []struct {
		name            string
		lastPicture     uint32
		firstNewPicture uint32
		wantMark        uint32
	}{
		{"plain", 140, 200, 141},
		{"wrapped", 0xffffffff, 20, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs, r, epoch := floorFixture(t)
			r.setLastPicture(1, "page-a", tc.lastPicture)
			measured := provenDocument(t, cs, epoch, 1)
			require.True(t, cs.CommitFrameBoundary(measured.Generation, "page-a", tc.firstNewPicture))
			mark := cs.FrameState().Timestamp
			require.Equal(t, tc.wantMark, mark)
			assert.False(t, rtpAtOrAfter(tc.lastPicture, mark),
				"a click on the old page's last picture is before the mark and never reaches the new page")
			assert.False(t, int32(tc.lastPicture-mark) >= 0, "the server's comparison agrees the old picture is refused")
			assert.True(t, rtpAtOrAfter(mark, mark), "a click on the picture at the mark is accepted")
			assert.True(t, rtpAtOrAfter(tc.firstNewPicture, mark), "a click on the new feed's first picture is accepted")
			assert.False(t, cs.CommitFrameBoundary(measured.Generation, "page-a", tc.lastPicture),
				"the server refuses a late boundary at the old page's picture time")
			assert.Equal(t, mark, cs.FrameState().Timestamp, "the announced mark stays")
			require.True(t, cs.CommitFrameBoundary(measured.Generation, "page-a", tc.firstNewPicture),
				"the first new-feed picture is accepted after the mark")
			assert.Equal(t, tc.firstNewPicture, cs.FrameState().Timestamp)
		})
	}
}

// Mere changes around a page do not inherit the floor: the announced time is
// exactly the first new-feed picture time, as before.
func TestDocumentPictureFloorKeepsTodaysValueForMereChanges(t *testing.T) {
	t.Run("tab change", func(t *testing.T) {
		cs, r, _ := floorFixture(t)
		r.setLastPicture(1, "page-a", 140)
		frame, err := cs.BeginFrameTransition("page-b", 800, 600, 1)
		require.NoError(t, err)
		require.True(t, cs.CommitFrameBoundary(frame.Generation, "page-b", 200))
		assert.Equal(t, uint32(200), cs.FrameState().Timestamp, "a mere tab change keeps the first new-feed picture time")
	})
	t.Run("resize after a ready page", func(t *testing.T) {
		cs, r, _ := floorFixture(t)
		r.setLastPicture(1, "page-a", 140)
		frame, err := cs.BeginFrameTransition("page-a", 1024, 768, 1)
		require.NoError(t, err)
		require.Equal(t, uint64(2), frame.Generation)
		require.True(t, cs.CommitFrameBoundary(frame.Generation, "page-a", 200))
		assert.Equal(t, uint32(200), cs.FrameState().Timestamp, "a mere resize keeps the first new-feed picture time")
	})
	t.Run("tab change before the first commit", func(t *testing.T) {
		cs, r, _ := floorFixture(t)
		r.setLastPicture(1, "page-a", 140)
		token, err := cs.beginDocumentTransition("page-a")
		require.NoError(t, err)
		_, err = cs.completeDocumentTransition(token, 1024, 768, 1)
		require.NoError(t, err)
		frame, err := cs.BeginFrameTransition("page-b", 800, 600, 1)
		require.NoError(t, err)
		require.True(t, cs.CommitFrameBoundary(frame.Generation, "page-b", 200))
		assert.Equal(t, uint32(200), cs.FrameState().Timestamp, "a tab change after the proof drops the saved floor")
	})
	t.Run("resize while a page change is pending", func(t *testing.T) {
		cs, r, _ := floorFixture(t)
		r.setLastPicture(1, "page-a", 140)
		token, err := cs.beginDocumentTransition("page-a")
		require.NoError(t, err)
		_, err = cs.BeginFrameTransition("page-a", 1024, 768, 1)
		require.NoError(t, err)
		measured, err := cs.completeDocumentTransition(token, 1024, 768, 1)
		require.NoError(t, err)
		require.True(t, cs.CommitFrameBoundary(measured.Generation, "page-a", 200))
		assert.Equal(t, uint32(200), cs.FrameState().Timestamp, "a resize before the proof drops the floor source")
	})
	t.Run("new connection before the proof", func(t *testing.T) {
		cs, r, _ := floorFixture(t)
		r.setLastPicture(1, "page-a", 140)
		token, err := cs.beginDocumentTransition("page-a")
		require.NoError(t, err)
		epoch := recoveryBind(t, cs, r.adapterRelay)
		measured, err := cs.completeDocumentTransition(token, 1024, 768, 1)
		require.NoError(t, err)
		_, err = cs.HandleIngestOfferForBinding(context.Background(), epoch, 1, "sdp", measured.Generation, "page-a")
		require.NoError(t, err)
		require.True(t, cs.CommitFrameBoundary(measured.Generation, "page-a", 200))
		assert.Equal(t, uint32(200), cs.FrameState().Timestamp, "a new connection before the proof cannot inherit the floor")
	})
	t.Run("new connection after the proof", func(t *testing.T) {
		cs, r, _ := floorFixture(t)
		r.setLastPicture(1, "page-a", 140)
		token, err := cs.beginDocumentTransition("page-a")
		require.NoError(t, err)
		measured, err := cs.completeDocumentTransition(token, 1024, 768, 1)
		require.NoError(t, err)
		epoch := recoveryBind(t, cs, r.adapterRelay)
		_, err = cs.HandleIngestOfferForBinding(context.Background(), epoch, 1, "sdp", measured.Generation, "page-a")
		require.NoError(t, err)
		require.True(t, cs.CommitFrameBoundary(measured.Generation, "page-a", 200))
		assert.Equal(t, uint32(200), cs.FrameState().Timestamp, "a new connection drops the saved floor")
	})
	t.Run("another page change in between", func(t *testing.T) {
		cs, r, epoch := floorFixture(t)
		r.setLastPicture(1, "page-a", 140)
		first, err := cs.beginDocumentTransition("page-a")
		require.NoError(t, err)
		_, err = cs.completeDocumentTransition(first, 1024, 768, 1)
		require.NoError(t, err)
		// The first new feed was never offered (its feed generation is not the
		// current feed); a second page change starts before the first commit.
		second, err := cs.beginDocumentTransition("page-a")
		require.NoError(t, err)
		measured, err := cs.completeDocumentTransition(second, 1024, 768, 1)
		require.NoError(t, err)
		_, err = cs.HandleIngestOfferForBinding(context.Background(), epoch, 1, "sdp", measured.Generation, "page-a")
		require.NoError(t, err)
		require.True(t, cs.CommitFrameBoundary(measured.Generation, "page-a", 200))
		assert.Equal(t, uint32(200), cs.FrameState().Timestamp, "another page change before the first commit keeps the new feed's own time")
	})
	t.Run("another page change for another tab in between", func(t *testing.T) {
		cs, r, epoch := floorFixture(t)
		r.setLastPicture(1, "page-a", 140)
		first, err := cs.beginDocumentTransition("page-a")
		require.NoError(t, err)
		second, err := cs.beginDocumentTransition("page-b")
		require.NoError(t, err)
		require.ErrorIs(t, first.ctx.Err(), context.Canceled)
		measured, err := cs.completeDocumentTransition(second, 1024, 768, 1)
		require.NoError(t, err)
		_, err = cs.HandleIngestOfferForBinding(context.Background(), epoch, 1, "sdp", measured.Generation, "page-b")
		require.NoError(t, err)
		require.True(t, cs.CommitFrameBoundary(measured.Generation, "page-b", 200))
		assert.Equal(t, uint32(200), cs.FrameState().Timestamp, "a page change for another tab never inherits the floor")
	})
	t.Run("stop", func(t *testing.T) {
		cs, r, _ := floorFixture(t)
		r.setLastPicture(1, "page-a", 140)
		token, err := cs.beginDocumentTransition("page-a")
		require.NoError(t, err)
		measured, err := cs.completeDocumentTransition(token, 1024, 768, 1)
		require.NoError(t, err)
		cs.Stop()
		assert.False(t, cs.CommitFrameBoundary(measured.Generation, "page-a", 200))
		assert.Equal(t, uint32(0), cs.FrameState().Timestamp, "a stopped capture announces no mark")
		assert.False(t, cs.FrameState().Ready)
	})
}

func TestDocumentPictureFloorIsTakenOnce(t *testing.T) {
	t.Run("first commit consumes the floor", func(t *testing.T) {
		cs, r, epoch := floorFixture(t)
		r.setLastPicture(1, "page-a", 140)
		measured := provenDocument(t, cs, epoch, 1)
		require.True(t, cs.CommitFrameBoundary(measured.Generation, "page-a", 200))
		require.Equal(t, uint32(141), cs.FrameState().Timestamp)
		require.True(t, cs.CommitFrameBoundary(measured.Generation, "page-a", 250))
		assert.Equal(t, uint32(250), cs.FrameState().Timestamp, "a later picture moves the mark to its own time")
		assert.False(t, cs.CommitFrameBoundary(measured.Generation, "page-a", 180),
			"a boundary earlier than the announced mark is refused")
		assert.Equal(t, uint32(250), cs.FrameState().Timestamp)
	})
	t.Run("the next page change samples its own last picture", func(t *testing.T) {
		cs, r, epoch := floorFixture(t)
		r.setLastPicture(1, "page-a", 140)
		first := provenDocument(t, cs, epoch, 1)
		require.True(t, cs.CommitFrameBoundary(first.Generation, "page-a", 200))
		require.Equal(t, uint32(141), cs.FrameState().Timestamp)
		// The new feed (the committed generation) forwards its own pictures.
		r.setLastPicture(first.Generation, "page-a", 260)
		second := provenDocument(t, cs, epoch, 2)
		require.True(t, cs.CommitFrameBoundary(second.Generation, "page-a", 300))
		assert.Equal(t, uint32(261), cs.FrameState().Timestamp, "the next page change uses the picture after its own last one")
	})
	t.Run("the next page change without a readable feed keeps todays value", func(t *testing.T) {
		cs, r, epoch := floorFixture(t)
		r.setLastPicture(1, "page-a", 140)
		first := provenDocument(t, cs, epoch, 1)
		require.True(t, cs.CommitFrameBoundary(first.Generation, "page-a", 200))
		r.forgetLastPicture()
		second := provenDocument(t, cs, epoch, 2)
		require.True(t, cs.CommitFrameBoundary(second.Generation, "page-a", 300))
		assert.Equal(t, uint32(300), cs.FrameState().Timestamp, "an old or missing sample is never reused")
	})
}

// Reading the last picture may wait for a relay writer, so it never happens
// while the session lock is held: a waiting relay must not block other
// session state reads or changes.
func TestDocumentPictureFloorSamplingDoesNotHoldTheSessionLock(t *testing.T) {
	cs, r, epoch := floorFixture(t)
	r.setLastPicture(1, "page-a", 140)
	token, err := cs.beginDocumentTransition("page-a")
	require.NoError(t, err)
	entered := make(chan struct{})
	release := make(chan struct{})
	r.setOnRead(func() {
		close(entered)
		<-release
	})
	type completion struct {
		frame CaptureFrameState
		err   error
	}
	done := make(chan completion, 1)
	go func() {
		frame, completeErr := cs.completeDocumentTransition(token, 1024, 768, 1)
		done <- completion{frame, completeErr}
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("the last picture was never read at proof")
	}
	state := make(chan CaptureFrameState, 1)
	go func() { state <- cs.FrameState() }()
	select {
	case got := <-state:
		require.Equal(t, uint64(2), got.Generation, "the pending page change is visible while the relay waits")
		require.False(t, got.Ready)
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("session state was blocked while the relay waited to report the last picture; the session lock was held")
	}
	close(release)
	select {
	case got := <-done:
		require.NoError(t, got.err)
		require.Equal(t, uint64(3), got.frame.Generation)
	case <-time.After(2 * time.Second):
		t.Fatal("document completion did not finish after the relay answered")
	}
	_, err = cs.HandleIngestOfferForBinding(context.Background(), epoch, 1, "sdp", 3, "page-a")
	require.NoError(t, err)
	require.True(t, cs.CommitFrameBoundary(3, "page-a", 200))
	assert.Equal(t, uint32(141), cs.FrameState().Timestamp, "the sample taken while unlocked is still installed")
}

// Chrome can start a second page change while the first is still pending (the
// address-bar command's change and the page's own event). The proof belongs
// to the last start, and the mark is the picture after the last one forwarded
// by the still-unchanged feed at the proof.
func TestDocumentPictureFloorRepeatedPageChangeKeepsItsPictureSource(t *testing.T) {
	cs, r, epoch := floorFixture(t)
	r.setLastPicture(1, "page-a", 100)
	first, err := cs.beginDocumentTransition("page-a")
	require.NoError(t, err)
	second, err := cs.beginDocumentTransition("page-a")
	require.NoError(t, err)
	require.ErrorIs(t, first.ctx.Err(), context.Canceled)
	require.NoError(t, second.ctx.Err())
	// An old-page picture is forwarded after the second start, before the proof.
	r.setLastPicture(1, "page-a", 140)
	measured, err := cs.completeDocumentTransition(second, 1024, 768, 1)
	require.NoError(t, err)
	_, err = cs.HandleIngestOfferForBinding(context.Background(), epoch, 1, "sdp", measured.Generation, "page-a")
	require.NoError(t, err)
	require.True(t, cs.CommitFrameBoundary(measured.Generation, "page-a", 200))
	assert.Equal(t, uint32(141), cs.FrameState().Timestamp,
		"the mark is the picture after the last one forwarded at the proof")
}

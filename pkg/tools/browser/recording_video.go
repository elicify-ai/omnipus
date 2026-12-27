package browser

// recording_video.go: the video of a recording. This part keeps the order of the
// steps, the file and the clean-up. Where the picture comes from is behind
// videoSource.

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	recordingVideoFile = "video.webm"
	// videoFinishTimeout is what the source gets for the last piece. The end of a
	// turn gives the whole recording 5 seconds.
	videoFinishTimeout = 3 * time.Second
	videoHoldTimeout   = 2 * time.Second
	// videoPictureTimeout is for the first picture of a capture that runs.
	videoPictureTimeout = 10 * time.Second
	videoDropTimeout    = time.Second
)

// videoSource delivers the live-view picture of a tab as pieces of one file.
type videoSource interface {
	// hold leaves out the picture while held is true. The time is left out too.
	hold(ctx context.Context, held bool) error
	// finish ends the video. The last piece is delivered when it returns.
	finish(ctx context.Context) error
	// close lets go of the picture. It may be called more than once, and after
	// finish.
	close()
}

// videoSink takes what a source delivers. Its functions never wait, so a source may
// call them from where it hears of a piece.
type videoSink struct {
	// piece takes the pieces, numbered from 0 without a gap.
	piece func(n int, data []byte)
	// lost says that no more pieces come.
	lost func(err error)
}

// startVideoSource is a variable so that a test can deliver pieces without the browser.
var startVideoSource = startTabVideo

// CaptureStarter gives the running live-view capture of a tab set, and starts it
// without a viewer when there is none.
type CaptureStarter func(ctx context.Context, mgr *BrowserManager, tabSet string) (*CaptureSession, error)

var captureStarter atomic.Pointer[CaptureStarter]

// SetCaptureStarter makes videos possible. The gateway calls it, because a capture
// needs its address and its settings.
func SetCaptureStarter(start CaptureStarter) { captureStarter.Store(&start) }

// videoBinding is the function through which the encoder page delivers a video.
const videoBinding = "__omnipusVideoPiece"

var lastVideoID atomic.Int64

// tabVideo records in the encoder page of the live view (captureext/embedded). The browser
// allows one capture per tab, so a recording and the live view share it.
type tabVideo struct {
	capture  *CaptureSession
	page     context.Context // the encoder page, until this video is closed
	id       string
	sink     videoSink
	finished atomic.Bool
	closing  sync.Once
	letGo    func()
}

// startTabVideo records the picture that the live view of the tab set shows. held says
// that a person drives already.
func startTabVideo(ctx context.Context, mgr *BrowserManager, tabSet string, held bool, sink videoSink) (videoSource, error) {
	start := captureStarter.Load()
	if start == nil || !mgr.cfg.LiveViewEnabled {
		return nil, errors.New("the live view is off")
	}
	capture, err := (*start)(ctx, mgr, tabSet)
	if err != nil {
		return nil, err
	}
	page, release, err := capture.useForVideo()
	if err != nil {
		return nil, err
	}
	page, stop := context.WithCancel(page)
	s := &tabVideo{
		capture: capture, page: page, sink: sink,
		id:    strconv.FormatInt(lastVideoID.Add(1), 10),
		letGo: func() { stop(); release() },
	}
	listenTab(page, s.hear)
	go func() {
		select {
		case <-capture.Done():
		case <-page.Done(): // closed, or the end of the capture took the page with it
		}
		if s.captureEnded() {
			sink.lost(errors.New("the live view of this tab ended, for example because a person opened it in another workspace"))
		}
	}()

	limit, cancel := context.WithTimeout(ctx, videoPictureTimeout)
	defer cancel()
	onPage, done := within(limit, page)
	_, err = ask(onPage, runtime.AddBinding, runtime.AddBindingParams{Name: videoBinding})
	done()
	if err == nil {
		err = s.tell(limit, fmt.Sprintf("start(%q, %t)", s.id, held), nil)
	}
	if err != nil && ctx.Err() == nil && limit.Err() != nil {
		err = fmt.Errorf("no picture arrived within %d seconds", int(videoPictureTimeout/time.Second))
	}
	if err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

// tell calls a function of the recorder in the page and waits until it is done.
func (s *tabVideo) tell(ctx context.Context, call string, res any) error {
	ctx, cancel := within(ctx, s.page)
	defer cancel()
	return runTab(ctx, evaluateScript("window.__omnipusVideo."+call, res, chromedp.EvalAwaitPromise))
}

// hear takes what the page delivers: "<id>:<number>:<piece>" or "<id>:lost:<reason>".
func (s *tabVideo) hear(ev any) {
	called, ok := ev.(*runtime.EventBindingCalled)
	if !ok || called.Name != videoBinding {
		return
	}
	id, rest, _ := strings.Cut(called.Payload, ":")
	if id != s.id {
		return
	}
	what, content, _ := strings.Cut(rest, ":")
	if what == "lost" {
		s.sink.lost(errors.New(content))
		return
	}
	n, err := strconv.Atoi(what)
	data, decodeErr := base64.StdEncoding.DecodeString(content)
	if pieceErr := errors.Join(err, decodeErr); pieceErr != nil {
		s.sink.lost(fmt.Errorf("a piece of the video could not be read: %w", pieceErr))
		return
	}
	s.sink.piece(n, data)
}

func (s *tabVideo) hold(ctx context.Context, held bool) error {
	return s.tell(ctx, fmt.Sprintf("hold(%q, %t)", s.id, held), nil)
}

func (s *tabVideo) finish(ctx context.Context) error {
	var away struct { // not-wire-format: the answer of the encoder page over CDP
		From int64 `json:"from"`
		MS   int64 `json:"ms"`
	}
	if err := s.tell(ctx, fmt.Sprintf("finish(%q)", s.id), &away); err != nil {
		return fmt.Errorf("the last seconds may be missing: %w", err)
	}
	s.finished.Store(true)
	if away.MS > 0 {
		return fmt.Errorf("the picture stands still for %d seconds from %s on, the tab delivered none",
			(away.MS+500)/1000, time.UnixMilli(away.From).Format("15:04:05"))
	}
	return nil
}

func (s *tabVideo) captureEnded() bool {
	select {
	case <-s.capture.Done():
		return true
	default:
		return false
	}
}

func (s *tabVideo) close() {
	s.closing.Do(func() {
		defer s.letGo()
		if s.finished.Load() || s.captureEnded() { // the recorder ended with it
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), videoDropTimeout)
		defer cancel()
		if err := s.tell(ctx, fmt.Sprintf("drop(%q)", s.id), nil); err != nil {
			logger.WarnCF("browser", "The recorder of a video could not be stopped",
				map[string]any{"error": err.Error()})
		}
	})
}

// recordingVideo writes the pieces of a source into the folder of a recording.
type recordingVideo struct {
	rec     *recording
	source  videoSource
	holding sync.Mutex // one hold after the other

	mu      sync.Mutex
	news    *sync.Cond // a piece came in, or none will
	waiting [][]byte
	next    int
	noMore  bool
	lostAt  time.Time // the zero time while the picture is there
	why     error     // why it was lost
	bytes   int64

	file    *os.File
	written chan struct{} // closes when the file is complete and closed
	fileErr error         // read it after written
}

// startRecordingVideo makes the file and starts the source. An error leaves nothing
// behind.
func startRecordingVideo(ctx context.Context, rec *recording) (*recordingVideo, error) {
	file, err := rec.createFile(recordingVideoFile)
	if err != nil {
		return nil, err
	}
	v := &recordingVideo{rec: rec, file: file, written: make(chan struct{})}
	v.news = sync.NewCond(&v.mu)
	go v.write()

	rec.mu.Lock()
	held := rec.paused
	rec.mu.Unlock()
	source, err := startVideoSource(ctx, rec.scope.mgr, rec.scope.sid, held, videoSink{piece: v.piece, lost: v.lost})
	v.mu.Lock()
	v.source = source
	err = errors.Join(err, v.why) // it may be lost already
	v.mu.Unlock()
	if err == nil {
		err = ctx.Err() // the call ended while it started
	}
	if err != nil {
		if source != nil {
			source.close()
		}
		v.end()
		<-v.written
		return nil, errors.Join(err, os.Remove(file.Name()))
	}
	return v, nil
}

// createFile makes an empty file in the folder of the recording, through the path
// check, and opens it for a file that grows.
func (rec *recording) createFile(name string) (*os.File, error) {
	path, refusal := saveInWorkFolder(rec.ctx, recordingTool, rec.scope.files, rec.folder+"/"+name, nil)
	if refusal != nil {
		return nil, errors.New(refusal.ContentForLLM())
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return nil, err
	}
	if err := rec.isInFolder(file, name); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

// isInFolder checks that an opened file is the one that the path check allows: the
// folder may have been replaced by a link in between.
func (rec *recording) isInFolder(file *os.File, name string) error {
	opened, err := file.Stat()
	if err != nil {
		return err
	}
	policy, err := tools.ResolveTurnFSPolicy(rec.ctx, rec.scope.files.agentHome, rec.scope.files.restrict)
	if err != nil {
		return err
	}
	handle, err := tools.ResolvePath(rec.ctx, policy, recordingTool, "", tools.FSOpWrite, rec.folder+"/"+name)
	if err != nil {
		return err
	}
	defer handle.Close()
	allowed, err := handle.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(opened, allowed) {
		return fmt.Errorf("%s was replaced while it was made: %w", name, fs.ErrInvalid)
	}
	return nil
}

// piece takes one piece. It only puts it in line.
func (v *recordingVideo) piece(n int, data []byte) {
	v.mu.Lock()
	inOrder := n == v.next
	if inOrder && !v.noMore {
		v.next++
		v.waiting = append(v.waiting, data)
		v.news.Signal()
	}
	v.mu.Unlock()
	if !inOrder {
		v.lost(fmt.Errorf("piece %d of the video is missing", v.next))
	}
}

// write puts the pieces into the file until none will come, and closes it. The file
// then plays up to the last complete piece.
func (v *recordingVideo) write() {
	defer close(v.written)
	for {
		v.mu.Lock()
		for len(v.waiting) == 0 && !v.noMore {
			v.news.Wait()
		}
		pieces := v.waiting
		v.waiting = nil
		v.mu.Unlock()
		if len(pieces) == 0 {
			v.fileErr = errors.Join(v.fileErr, v.file.Close())
			return
		}
		for _, data := range pieces {
			if v.fileErr != nil {
				break
			}
			var n int
			n, v.fileErr = v.file.Write(data)
			v.mu.Lock()
			v.bytes += int64(n)
			v.mu.Unlock()
			v.rec.addVideo(int64(n))
			if v.fileErr != nil {
				v.lost(v.fileErr)
			}
		}
	}
}

// end lets no more pieces in. What is in line is still written.
func (v *recordingVideo) end() {
	v.mu.Lock()
	v.noMore = true
	v.news.Signal()
	v.mu.Unlock()
}

// lost goes on without video and notes from when. Only the first call counts, and
// none after the video has ended.
func (v *recordingVideo) lost(err error) {
	v.mu.Lock()
	if v.noMore {
		v.mu.Unlock()
		return
	}
	v.noMore, v.lostAt, v.why = true, time.Now(), err
	source := v.source
	v.news.Signal()
	v.mu.Unlock()
	if source == nil {
		return // still starting, and the start fails with this error
	}
	go func() { // the source or the recording may be waiting for us
		source.close()
		v.rec.note("no video from here on: " + err.Error())
	}()
}

// pause leaves out the time in which a person drives. It goes by what the recording
// says now, so two changes in quick succession end in the right state.
func (v *recordingVideo) pause(ctx context.Context) error {
	v.holding.Lock()
	defer v.holding.Unlock()
	v.rec.mu.Lock()
	held := v.rec.paused
	v.rec.mu.Unlock()
	v.mu.Lock()
	source, over := v.source, v.noMore
	v.mu.Unlock()
	if source == nil || over {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, videoHoldTimeout)
	defer cancel()
	err := source.hold(ctx, held)
	if err != nil && held {
		// It may still take the picture, and that is the person's now.
		v.lost(fmt.Errorf("it could not be paused while a person drives: %w", err))
	} else if err != nil {
		v.lost(fmt.Errorf("it did not go on after a person drove: %w", err))
	}
	return err
}

// stop ends the video and closes the file. The error says what is missing.
func (v *recordingVideo) stop(ctx context.Context) error {
	v.mu.Lock()
	source, over := v.source, v.noMore
	v.mu.Unlock()
	var err error
	if !over {
		// With an ended ctx too: the browser may still be there, and the last piece is
		// worth a moment. The limit is its own.
		limit, cancel := context.WithTimeout(context.WithoutCancel(ctx), videoFinishTimeout)
		err = source.finish(limit)
		cancel()
	}
	v.end()
	source.close()
	<-v.written // only writing to the disk is left

	v.mu.Lock()
	defer v.mu.Unlock()
	switch {
	case v.bytes == 0:
		err = errors.Join(errors.New("no picture arrived"), err, v.fileErr)
		if removeErr := os.Remove(v.file.Name()); removeErr != nil { // the empty file made here
			logger.WarnCF("browser", "The empty video of a recording could not be removed",
				map[string]any{"error": removeErr.Error()})
		}
		return err
	case v.why != nil:
		return fmt.Errorf("it ends at %s: %w", v.lostAt.Format("15:04:05"), v.why)
	case err != nil:
		return errors.Join(err, v.fileErr)
	}
	return v.fileErr
}

// there reports whether the file holds a video.
func (v *recordingVideo) there() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.bytes > 0
}

package browser

// recording.go: record a run. A folder in the working folder gets a list of what
// the agent did (steps.md) and a picture of the visible part after every action,
// and on request a video.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Limits of one recording. They are variables so that a test can lower them.
var (
	maxRecordedPictures       = 200
	maxRecordedVideo          = 10 * time.Minute
	maxRecordedBytes    int64 = 300 << 20
)

const (
	recordingsFolder      = "recordings"
	recordingSteps        = "steps.md"
	recordingTool         = "browser_screenshot"
	recordingPictureLimit = 3 * time.Second
)

// recording is one running recording. It belongs to one agent and the tabs of its
// chat.
type recording struct {
	// ctx is that of the call that started it, without its end: every file goes
	// through the same path check as that call.
	ctx   context.Context
	scope turnScope
	audit *audit.Logger
	id    recordingID
	// folder is relative to the working folder, place the absolute path.
	folder, place string
	started       time.Time
	video         *recordingVideo
	timer         *time.Timer
	// dropTurnEnd takes the recording out of what the end of the turn closes.
	dropTurnEnd func()

	mu       sync.Mutex
	lines    []string
	steps    int
	pictures int
	bytes    int64
	paused   bool // a person drives
	ended    bool
	why      string // why it ended by itself, a complete sentence
	whole    bool   // why names the problem too
	problem  error  // what could not be written last
	shown    string // the tab set whose tab was recorded last
	filmed   string // the tab set that the video shows, "" without a video
}

type recordingID struct {
	mgr    *BrowserManager
	tabSet string
	agent  string
}

// ofAnyManager is the id under which a recording waits until the agent was told: a
// changed setting gives the agent a new manager.
func (id recordingID) ofAnyManager() recordingID {
	id.mgr = nil
	return id
}

// recordings holds the running recordings, and those that ended by themselves
// until the agent was told (by ofAnyManager).
var recordings = struct {
	sync.Mutex
	running map[recordingID]*recording
	untold  map[recordingID]*recording
}{running: map[recordingID]*recording{}, untold: map[recordingID]*recording{}}

func recordingIDOf(ctx context.Context, scope turnScope) recordingID {
	return recordingID{scope.mgr, sessionKey(scope.key, scope.home), tools.ToolAgentID(ctx)}
}

func recordingOf(id recordingID) *recording {
	recordings.Lock()
	defer recordings.Unlock()
	return recordings.running[id]
}

var (
	_ = watchCalls(callWatcher{ended: recordAction})
	_ = noteResults(recordingNotes)
	_ = watchWheel(wheelWatcher{name: "recording", changed: pauseRecordings})
)

// ---------------------------------------------------------------------------
// Start and stop
// ---------------------------------------------------------------------------

const (
	personDrivesRow = "a person drives, nothing is recorded"
	turnEnded       = "the turn ended"
	browserGone     = "the browser was restarted or switched off"
)

// startRecording begins a recording. A refusal is a complete result, and leaves
// no folder behind.
func startRecording(ctx context.Context, scope turnScope, aud *audit.Logger, video bool) (*recording, *tools.ToolResult) {
	if video {
		if can := scope.mgr.CaptureVideoCapability(); !can.Capable {
			return nil, noVideoResult(can.Reason)
		}
	}
	rec := &recording{
		ctx: context.WithoutCancel(ctx), scope: scope, audit: aud,
		id: recordingIDOf(ctx, scope), started: time.Now(), shown: scope.sid,
	}
	if video {
		rec.filmed = scope.sid
	}
	// The lock is held until the folder is known: a second call at the same moment
	// waits for it to name that folder.
	rec.mu.Lock()
	recordings.Lock()
	other := recordings.running[rec.id]
	if other == nil {
		recordings.running[rec.id] = rec
	}
	recordings.Unlock()
	if other != nil {
		rec.mu.Unlock()
		other.mu.Lock()
		place := other.place
		other.mu.Unlock()
		return nil, tools.ErrorResult(fmt.Sprintf(
			"%s: a recording is already running in %s. Stop it first.", recordingTool, place))
	}
	if rec.paused = rec.personDrives(scope.sid); rec.paused {
		// Taken before the recording could hear of it.
		rec.line("", "", personDrivesRow, "")
	}
	refusal := rec.makeFolder()
	if refusal != nil {
		rec.ended = true
	}
	rec.mu.Unlock()
	if refusal != nil {
		rec.forget(false)
		return nil, refusal
	}

	if video {
		// Without rec.mu: the video tells the recording what it wrote.
		v, err := startRecordingVideo(ctx, rec)
		if err != nil {
			rec.mu.Lock()
			rec.ended = true
			rec.mu.Unlock()
			rec.forget(false)
			if removeErr := rec.remove(rec.folder); removeErr != nil { // only this folder, and only empty
				logger.WarnCF("browser", "The folder of a recording that did not start could not be removed",
					map[string]any{"folder": rec.folder, "error": removeErr.Error()})
			}
			return nil, noVideoResult(err.Error())
		}
		rec.mu.Lock()
		rec.video = v
		rec.timer = time.AfterFunc(maxRecordedVideo, func() { rec.reached(videoTime(maxRecordedVideo)) })
		ended, taken := rec.ended, rec.paused
		rec.mu.Unlock()
		if taken && !ended { // a person may have taken the wheel before there was a video to pause
			if err := v.pause(ctx); err != nil {
				logger.WarnCF("browser", "The video of a recording could not be paused",
					map[string]any{"folder": rec.folder, "error": err.Error()})
			}
		}
		if ended { // stopped while the video was starting, so nobody else stops it
			rec.timer.Stop()
			err := v.stop(ctx)
			return nil, tools.ErrorResult(strings.TrimSpace(fmt.Sprintf(
				"%s: the recording was stopped while it started. %s", recordingTool, errorText(err))))
		}
	}

	rec.mu.Lock()
	rec.lines = append([]string{
		"# Recording of " + rec.started.Format("2006-01-02 15:04:05"), "",
		"| Time | Tool | Target | Result | Picture |", "|---|---|---|---|---|",
	}, rec.lines...)
	refusal = rec.writeSteps()
	rec.mu.Unlock()
	if refusal != nil {
		_ = rec.close(ctx, "steps.md could not be written") // the refusal says it
		return nil, refusal
	}

	// Without rec.mu: when the turn is over already, the undo runs right here.
	drop, err := scope.mgr.atTurnEnd(ctx, "recording", func(ctx context.Context) error {
		why := turnEnded
		if turnGoesOn(ctx) {
			why = browserGone
		}
		if err := rec.close(ctx, why); err != nil {
			return fmt.Errorf("the recording in %s is not complete: %w", rec.folder, err)
		}
		return nil
	})
	if err != nil {
		return nil, tools.ErrorResult(recordingTool + ": the recording could not start: " + err.Error())
	}
	rec.mu.Lock()
	rec.dropTurnEnd = drop
	ended := rec.ended
	rec.mu.Unlock()
	if ended { // it reached a limit meanwhile
		drop()
	}
	rec.logEvent("started", hostOfActiveTab(scope.mgr, scope.sid))
	return rec, nil
}

func noVideoResult(reason string) *tools.ToolResult {
	return tools.ErrorResult(fmt.Sprintf("%s: video needs the live view, which is not available here: %s. "+
		"Start again without video; steps and pictures are recorded.", recordingTool, strings.TrimRight(reason, ".")))
}

// makeFolder makes a folder of its own for the recording.
func (rec *recording) makeFolder() *tools.ToolResult {
	policy, err := tools.ResolveTurnFSPolicy(rec.ctx, rec.scope.files.agentHome, rec.scope.files.restrict)
	if err != nil {
		return tools.PermissionDeniedResult(recordingTool, err, recordingTool+": failed to resolve filesystem policy: "+err.Error())
	}
	name := rec.started.Format("2006-01-02_15-04-05")
	for n := 2; ; n++ {
		rec.folder = recordingsFolder + "/" + name
		handle, err := tools.ResolvePath(rec.ctx, policy, recordingTool, "", tools.FSOpWrite, rec.folder)
		if err != nil {
			return tools.PermissionDeniedResult(recordingTool, err, err.Error())
		}
		_, err = handle.Stat()
		if err == nil {
			_ = handle.Close()
			name = rec.started.Format("2006-01-02_15-04-05") + fmt.Sprintf("-%d", n)
			continue
		}
		rec.place, err = handle.RealPath()
		if err == nil {
			// A call that ran without a question may only write where it was allowed to.
			if moved := tools.RecheckAutoPin(rec.ctx, recordingTool, policy, rec.place, fspolicy.PathGrantAccessWrite); moved != nil {
				_ = handle.Close()
				return tools.PermissionDeniedResult(recordingTool, moved, moved.Error())
			}
			err = handle.MkdirAll(0o755)
		}
		_ = handle.Close()
		if err != nil {
			return tools.ErrorResult(recordingTool + ": the folder of the recording could not be made: " + err.Error())
		}
		return nil
	}
}

// stopRecording ends the agent's recording and says where it is. One that ended by
// itself and that the agent was not told about yet counts too.
func stopRecording(ctx context.Context, scope turnScope) *tools.ToolResult {
	id := recordingIDOf(ctx, scope)
	recordings.Lock()
	rec := recordings.running[id]
	if rec == nil {
		rec = recordings.untold[id.ofAnyManager()]
		delete(recordings.untold, id.ofAnyManager())
	}
	recordings.Unlock()
	if rec == nil {
		return tools.ErrorResult(recordingTool + ": no recording is running. Nothing was done.")
	}
	_ = rec.close(ctx, "stopped") // the result names it
	return jsonResult(rec.result())
}

// reached ends the recording at one of its limits. The next result tells it.
func (rec *recording) reached(limit string) {
	rec.endByItself(fmt.Sprintf("the recording stopped: %s reached. It is kept in %s.", limit, rec.place))
}

func (rec *recording) endByItself(why string) {
	rec.mu.Lock()
	if rec.ended || rec.why != "" {
		rec.mu.Unlock()
		return
	}
	rec.why = why
	rec.mu.Unlock()
	_ = rec.close(rec.ctx, why) // the next result names it
}

// close ends the recording once and keeps what it has. It takes less than the time
// that a turn gives each thing it closes. The error says what is missing then.
func (rec *recording) close(ctx context.Context, why string) error {
	rec.mu.Lock()
	if rec.ended {
		rec.mu.Unlock()
		return nil
	}
	rec.ended = true
	if rec.timer != nil {
		rec.timer.Stop()
	}
	video, drop, shown := rec.video, rec.dropTurnEnd, rec.shown
	rec.mu.Unlock()
	// Asked before the video ends, which takes a moment.
	host := ""
	if !rec.personDrives(shown) {
		host = hostOfActiveTab(rec.scope.mgr, shown)
	}

	var videoErr error
	if video != nil {
		videoErr = video.stop(ctx) // may call back into rec, so without its lock
	}
	rec.mu.Lock()
	missing := videoErr
	if videoErr != nil {
		rec.line("", "", "the video is not complete: "+videoErr.Error(), "")
	}
	rec.line("", "", "end of the recording: "+why, "")
	if refusal := rec.writeSteps(); refusal != nil {
		missing = errors.New(refusal.ContentForLLM())
		if videoErr != nil {
			missing = fmt.Errorf("%w; the video: %w", missing, videoErr)
		}
	}
	if missing != nil {
		rec.problem = missing
	}
	if why == browserGone && rec.why == "" {
		rec.why, rec.whole = fmt.Sprintf("your last recording ended because %s. It is kept in %s.", browserGone, rec.place), true
		if rec.problem != nil {
			rec.why = fmt.Sprintf("your last recording ended because %s, and part of it is missing: %s. The rest is kept in %s.",
				browserGone, strings.TrimRight(rec.problem.Error(), "."), rec.place)
		}
	}
	untold := rec.why != "" || missing != nil && why == turnEnded
	rec.mu.Unlock()
	rec.forget(untold)
	if drop != nil {
		drop()
	}
	rec.logEvent("ended", host)
	return missing
}

// forget takes the recording out of the running ones. untold keeps it until the
// agent's next result.
func (rec *recording) forget(untold bool) {
	recordings.Lock()
	defer recordings.Unlock()
	if recordings.running[rec.id] == rec {
		delete(recordings.running, rec.id)
	}
	if untold {
		recordings.untold[rec.id.ofAnyManager()] = rec
	}
}

// notice is what the agent hears of a recording that it did not stop itself.
func (rec *recording) notice() string {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	switch {
	case rec.problem == nil || rec.whole:
		return rec.why
	case rec.why == "":
		return fmt.Sprintf("your last recording ended with the turn, and part of it is missing: %s. The rest is kept in %s.",
			strings.TrimRight(rec.problem.Error(), "."), rec.place)
	}
	return fmt.Sprintf("%s Part of it is missing: %s.", rec.why, strings.TrimRight(rec.problem.Error(), "."))
}

// result is what the agent reads when it stops the recording.
func (rec *recording) result() map[string]any {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	out := map[string]any{
		"success": true, "folder": rec.place, "steps": rec.steps, "pictures": rec.pictures,
	}
	if rec.video != nil && rec.video.there() {
		out["video"] = rec.place + "/" + recordingVideoFile
	}
	if rec.why != "" {
		out["note"] = rec.why
	}
	if rec.problem != nil {
		out["problem"] = "part of the recording is missing: " + rec.problem.Error()
	}
	return out
}

func videoTime(d time.Duration) string {
	if d%time.Minute == 0 {
		return fmt.Sprintf("%d minutes", int(d/time.Minute))
	}
	return d.String()
}

// ---------------------------------------------------------------------------
// During the run
// ---------------------------------------------------------------------------

// recordAction adds what the agent just did, and a picture of what it led to.
func recordAction(ctx context.Context, call browserCall, result *tools.ToolResult) {
	if !writeClassBrowserTools[call.tool] && call.tool != "browser_handle_dialog" {
		return
	}
	rec := recordingOf(recordingIDOf(ctx, call.scope))
	if rec == nil || result != nil && result.Deferred != nil { // nothing was done
		return
	}
	rec.mu.Lock()
	rec.shown = call.scope.sid
	full := rec.pictures >= maxRecordedPictures
	elsewhere := rec.video != nil && rec.filmed != "" && rec.filmed != call.scope.sid
	rec.mu.Unlock()
	// While a person drives, the agent works in tabs of its own and comes back.
	if elsewhere && !rec.personDrives(call.scope.sid) {
		rec.leaveVideo(ctx)
	}
	if full {
		rec.reached(fmt.Sprintf("%d pictures", maxRecordedPictures))
		return
	}

	target, sent := actionTarget(call.tool, call.args)
	outcome := "ok"
	switch {
	case result == nil:
		outcome = "the tool crashed"
	case result.IsError:
		outcome = withoutSent(result.ContentForLLM(), sent)
	case errors.Is(result.Err, errHalfDone):
		outcome = "not finished"
	}

	picture, missing := rec.pictureAfter(ctx, call.scope)

	if end := rec.add(call.tool, target, outcome, picture, missing); end != nil {
		end()
	}
}

// leaveVideo ends the video, because the agent went on in tabs that it does not
// show. Steps and pictures go on.
func (rec *recording) leaveVideo(ctx context.Context) {
	rec.mu.Lock()
	video := rec.video
	rec.filmed = ""
	rec.mu.Unlock()
	video.lost(errors.New("the agent went on in other tabs"))
	// A person may drive the tabs that it showed. That no longer matters here. The
	// list is saved again with this action, so an error shows there.
	_ = rec.pause(ctx, false)
}

// add writes one action down. It returns how the recording ends if this action
// ended it.
func (rec *recording) add(tool, target, outcome string, picture []byte, missing string) (end func()) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.ended {
		return nil
	}
	if rec.bytes+int64(len(picture)) > maxRecordedBytes {
		return func() { rec.reached(fileLimit(maxRecordedBytes)) }
	}
	shown := missing
	if picture != nil {
		name := fmt.Sprintf("%03d.jpg", rec.pictures+1)
		_, refusal := saveInWorkFolder(rec.ctx, recordingTool, rec.scope.files, rec.folder+"/"+name, picture)
		if refusal != nil {
			shown = "no picture: " + refusal.ContentForLLM()
			rec.problem = errors.New(refusal.ContentForLLM())
		} else {
			rec.pictures++
			rec.bytes += int64(len(picture))
			shown = name
		}
	}
	rec.steps++
	rec.line(tool, target, outcome, shown)
	if refusal := rec.writeSteps(); refusal != nil {
		// Without its list the recording is worth nothing: end it and say so.
		why := fmt.Sprintf("the recording stopped: %s. It is kept in %s.",
			strings.TrimRight(refusal.ContentForLLM(), "."), rec.place)
		return func() { rec.endByItself(why) }
	}
	return nil
}

// addVideo counts what was written to the video. When the limit is reached it
// ends the recording, beside the caller, which the end waits for.
func (rec *recording) addVideo(bytes int64) {
	rec.mu.Lock()
	rec.bytes += bytes
	full := rec.bytes > maxRecordedBytes && !rec.ended
	rec.mu.Unlock()
	if full {
		go rec.reached(fileLimit(maxRecordedBytes))
	}
}

// personDrives says whether a person has the wheel, of the chat's tabs or of tabSet.
// Nothing is recorded then.
func (rec *recording) personDrives(tabSet string) bool {
	live := rec.scope.mgr.Live()
	return live.IsStoodDown(rec.id.tabSet) || live.IsStoodDown(tabSet)
}

// pictureAfter takes the picture of the visible part, or says why there is none.
func (rec *recording) pictureAfter(call context.Context, scope turnScope) (picture []byte, missing string) {
	held := func() bool { return rec.personDrives(scope.sid) }
	switch {
	case held():
		return nil, "no picture: a person drives"
	case call.Err() != nil:
		return nil, "no picture: the turn was stopped"
	case scope.mgr.PendingDialogOn(scope.sid) != nil:
		return nil, "no picture: a dialog is open"
	}
	tab, err := scope.mgr.activeTabContext(scope.sid)
	if err != nil {
		return nil, "no picture: " + err.Error()
	}
	ctx, cancel := within(call, tab)
	defer cancel()
	ctx, stop := context.WithTimeout(ctx, recordingPictureLimit)
	defer stop()
	picture, err = takePicture(ctx, nil, false)
	switch {
	case held(): // taken over while the picture was made: it is the person's now
		return nil, "no picture: a person drives"
	case err != nil:
		return nil, "no picture: " + err.Error()
	}
	return picture, ""
}

// pauseRecordings notes the time in which a person drives. Nothing of it is
// recorded.
func pauseRecordings(ctx context.Context, m *BrowserManager, tabSet string, held bool) error {
	recordings.Lock()
	var found []*recording
	for id, rec := range recordings.running {
		if id.mgr == m {
			found = append(found, rec)
		}
	}
	recordings.Unlock()
	var all error
	for _, rec := range found {
		rec.mu.Lock()
		filmed := rec.filmed
		rec.mu.Unlock()
		if tabSet != rec.id.tabSet && tabSet != filmed {
			continue
		}
		// Of the chat's tabs and those in the video, one may be given back while a
		// person still drives the other.
		still := filmed != "" && rec.personDrives(filmed)
		all = errors.Join(all, rec.pause(ctx, held || still))
	}
	return all
}

func (rec *recording) pause(ctx context.Context, held bool) error {
	rec.mu.Lock()
	if rec.ended || rec.paused == held {
		rec.mu.Unlock()
		return nil
	}
	rec.paused = held
	video := rec.video
	text := "the agent drives again, the recording goes on"
	if held {
		text = personDrivesRow
	}
	rec.line("", "", text, "")
	refusal := rec.writeSteps()
	rec.mu.Unlock()
	var err error
	if refusal != nil {
		err = errors.New(refusal.ContentForLLM())
	}
	if video != nil {
		err = errors.Join(err, video.pause(ctx))
	}
	return err
}

// recordingNotes tells the agent once that its recording ended by itself, or that
// what the end of the turn left of it is not complete.
func recordingNotes(ctx context.Context, scope turnScope) []resultNote {
	id := recordingIDOf(ctx, scope)
	if scope.mgr.Live().IsStoodDown(id.tabSet) {
		return nil
	}
	recordings.Lock()
	rec := recordings.untold[id.ofAnyManager()]
	delete(recordings.untold, id.ofAnyManager())
	recordings.Unlock()
	if rec == nil {
		return nil
	}
	return []resultNote{{name: "recording", value: rec.notice()}}
}

// ---------------------------------------------------------------------------
// steps.md
// ---------------------------------------------------------------------------

// line adds one row. The caller holds rec.mu.
func (rec *recording) line(tool, target, outcome, picture string) {
	cells := []string{time.Now().Format("15:04:05"), tool, target, outcome, picture}
	for i, c := range cells {
		cells[i] = strings.ReplaceAll(strings.Join(strings.Fields(c), " "), "|", `\|`)
	}
	rec.lines = append(rec.lines, "| "+strings.Join(cells, " | ")+" |")
}

// note adds a row that belongs to no action.
func (rec *recording) note(text string) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.ended {
		return // the last row of the list says it
	}
	rec.line("", "", text, "")
	if refusal := rec.writeSteps(); refusal != nil {
		rec.problem = errors.New(refusal.ContentForLLM())
	}
}

// writeSteps saves the list as a whole, so that it is complete at any moment. The
// caller holds rec.mu.
func (rec *recording) writeSteps() *tools.ToolResult {
	_, refusal := saveInWorkFolder(rec.ctx, recordingTool, rec.scope.files, rec.folder+"/"+recordingSteps,
		[]byte(strings.Join(rec.lines, "\n")+"\n"))
	return refusal
}

// actionTarget says what a call was about, without anything that it typed, chose
// or ran. sent holds those texts, and the full addresses.
func actionTarget(tool string, args map[string]any) (target string, sent []string) {
	switch tool {
	case "browser_navigate", "browser_open_tab":
		if address, _ := args["url"].(string); address != "" {
			target = bareAddress(address)
			if target != address {
				sent = append(sent, address)
			}
		} else if action, _ := args["action"].(string); action != "" {
			target = action
		}
		sent = append(sent, textsIn(args["answers"])...)
	case "browser_switch_tab", "browser_close_tab":
		if i, ok := args["index"]; ok {
			target = fmt.Sprintf("tab %v", i)
		}
	case "browser_evaluate":
		sent = textsIn(args["js"])
	case "browser_handle_dialog":
		sent = textsIn(args["prompt_text"])
	default:
		target = targetName(args, tool != "browser_type")
		for _, key := range []string{"label", "value"} {
			sent = append(sent, textsIn(args[key])...)
		}
	}
	switch tool {
	case "browser_type":
		sent = append(sent, textsIn(args["text"])...)
		fields, _ := args["fields"].([]any)
		names := make([]string, 0, len(fields))
		for _, f := range fields {
			field, _ := f.(map[string]any)
			names = append(names, targetName(field, false))
			sent = append(sent, textsIn(field["text"])...)
			sent = append(sent, textsIn(field["option"])...)
		}
		if len(names) > 0 {
			target = strings.Join(names, ", ")
		}
	case "browser_press_key":
		// A single character may be part of a password.
		if key, _ := args["key"].(string); utf8.RuneCountInString(key) > 1 && !strings.HasPrefix(key, "Shift+") {
			target = strings.TrimSpace(key + " " + target)
		} else {
			target = strings.TrimSpace("a character " + target)
		}
	case "browser_click":
		if to, ok := args["drag_to"].(map[string]any); ok {
			target += " to " + targetName(to, true)
		}
	}
	return target, sent
}

// targetName is the element or the point that args name.
func targetName(args map[string]any, textFinds bool) string {
	loc, err := parseLocatorArgs(recordingTool, args, textFinds)
	name := ""
	switch {
	case err == nil && !loc.empty():
		name = displayLocator(loc)
		if loc.Index != nil {
			name += fmt.Sprintf(" (index %d)", *loc.Index)
		}
	case args["x"] != nil && args["y"] != nil:
		name = fmt.Sprintf("the point %v, %v", args["x"], args["y"])
	}
	if frame, _ := args["frame"].(string); frame != "" {
		name = strings.TrimSpace(name + " in the embedded page " + quoted(bareAddress(frame)))
	}
	return name
}

// bareAddress is an address without what may hold a secret.
func bareAddress(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		address, _, _ = strings.Cut(address, "?")
		return address
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	return u.String()
}

// textsIn returns every text in a value of a call.
func textsIn(v any) (all []string) {
	switch v := v.(type) {
	case string:
		if v != "" {
			all = append(all, v)
		}
	case []any:
		for _, e := range v {
			all = append(all, textsIn(e)...)
		}
	case map[string]any:
		for _, e := range v {
			all = append(all, textsIn(e)...)
		}
	}
	return all
}

// withoutSent takes what the agent sent out of an error text.
func withoutSent(text string, sent []string) string {
	for _, s := range sent {
		if !strings.Contains(text, s) {
			continue
		}
		if utf8.RuneCountInString(s) < 4 {
			// Too short to cut out of a text and still leave it readable.
			return "failed"
		}
		text = strings.ReplaceAll(text, s, "(left out)")
	}
	return text
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return "The video is not complete: " + err.Error()
}

func fileLimit(n int64) string { return fmt.Sprintf("%d MB", n>>20) }

// ---------------------------------------------------------------------------
// Audit
// ---------------------------------------------------------------------------

// logEvent writes that the recording began or ended. host is that of the page the
// tab showed at that moment, empty when there was none or a person drove.
func (rec *recording) logEvent(what, host string) {
	if rec.audit == nil {
		return
	}
	details := map[string]any{
		"workspace_id": rec.scope.key.WorkspaceID(),
		"browsing_key": rec.scope.key.String(),
		"tab_owner":    rec.scope.home.String(),
		"host":         host,
		"recording":    what,
		"folder":       rec.folder,
		"video":        rec.video != nil,
	}
	err := rec.audit.Log(&audit.Entry{
		Timestamp: time.Now().UTC(),
		Event:     audit.EventBrowserRecording,
		Decision:  audit.DecisionAllow,
		AgentID:   tools.ToolAgentID(rec.ctx),
		SessionID: tools.ToolTranscriptSessionID(rec.ctx),
		Details:   details,
	})
	if err != nil {
		logger.ErrorCF("browser", "The audit entry of a recording could not be written",
			map[string]any{"folder": rec.folder, "error": err.Error()})
	}
}

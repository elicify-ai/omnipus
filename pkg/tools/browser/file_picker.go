package browser

// file_picker.go: handing files to a page: into a file field, through a button
// that opens a file picker, or dropped on an area.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/dom"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"golang.org/x/text/unicode/norm"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Upload limits are variables so that tests can lower them.
var (
	maxUploadFiles       = 20
	maxUploadBytes int64 = 500 << 20
	// filePickerTimeout is how long a clicked button has to open its picker.
	filePickerTimeout = 5 * time.Second
	// handOverCheckTimeout is how long a page has to say which files its field holds.
	handOverCheckTimeout = 2 * time.Second
)

// ---------------------------------------------------------------------------
// Catching a file picker
// ---------------------------------------------------------------------------

// filePicker is the picker that a page tries to open while it is caught.
type filePicker struct {
	opened chan *page.EventFileChooserOpened
}

// catchFilePicker makes the browser report a file picker of the element's page
// instead of showing it on this computer's screen. Call it before the click.
// release must run when the click has been dealt with.
func catchFilePicker(el *foundElement) (picker *filePicker, release func(), err error) {
	listening, stop := context.WithCancel(el.ctx)
	picker = &filePicker{opened: make(chan *page.EventFileChooserOpened, 1)}
	listenTab(listening, func(ev any) {
		if ev, ok := ev.(*page.EventFileChooserOpened); ok {
			select {
			case picker.opened <- ev:
			default:
			}
		}
	})
	if err := interceptFilePicker(el.ctx, true); err != nil {
		stop()
		return nil, nil, err
	}
	return picker, func() {
		stop()
		off := make(chan struct{})
		go func() {
			defer close(off)
			ctx, cancel := context.WithTimeout(context.WithoutCancel(el.ctx), 2*time.Second)
			defer cancel()
			if err := interceptFilePicker(ctx, false); err != nil && !isPageGone(err) {
				logger.WarnCF("browser", "File pickers of a page stay caught until it closes",
					map[string]any{"error": err.Error()})
			}
		}()
		// A page that is on its way out answers late, so don't outlast the call.
		select {
		case <-off:
		case <-el.ctx.Done():
		}
	}, nil
}

func interceptFilePicker(ctx context.Context, on bool) error {
	_, err := ask(ctx, page.SetInterceptFileChooserDialog, page.SetInterceptFileChooserDialogParams{Enabled: on})
	return err
}

// caught returns the picker that the page has tried to open so far, or nil.
func (p *filePicker) caught() *page.EventFileChooserOpened {
	select {
	case ev := <-p.opened:
		return ev
	default:
		return nil
	}
}

// wait returns the picker as soon as the page tries to open it, or nil when the
// limit passes.
func (p *filePicker) wait(ctx context.Context, limit time.Duration) (*page.EventFileChooserOpened, error) {
	timeUp := time.NewTimer(limit)
	defer timeUp.Stop()
	select {
	case ev := <-p.opened:
		return ev, nil
	case <-timeUp.C:
		return nil, nil //nolint:nilnil // No picker within the limit is an answer, see above.
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// opensPickerErr is the answer of browser_click to such a button.
func opensPickerErr(tool string) error {
	return fmt.Errorf("%s: this button opens a file picker. Use browser_upload_file with the same locator to choose files.", tool)
}

// ---------------------------------------------------------------------------
// The files
// ---------------------------------------------------------------------------

// uploadFile is one file that the agent may read.
type uploadFile struct {
	given    string // the path as the agent wrote it
	resolved string
	size     int64
	changed  time.Time // when the file was last written
}

// uploadRefusedError says why no file may be attached. code is a word for the audit
// log. file is the one path that could not be used; it is empty if the call as a
// whole is refused: too many files, or files that were handed over before.
type uploadRefusedError struct {
	file, code string
	text       string
}

func (r *uploadRefusedError) Error() string { return r.text }

// readableFiles checks all paths before any of them is handed to a page. What
// the agent may upload is exactly what read_file opens for it.
func readableFiles(ctx context.Context, tool string, files fileAccess, paths []string) ([]uploadFile, *uploadRefusedError) {
	if len(paths) > maxUploadFiles {
		return nil, &uploadRefusedError{code: "too_many_files", text: fmt.Sprintf(
			"%s: %d files were given, at most %d can be attached at once. No file was attached.", tool, len(paths), maxUploadFiles)}
	}
	readable := make([]uploadFile, len(paths))
	for i, given := range paths {
		file, code, err := readableFile(ctx, tool, files, given)
		if err != nil {
			return nil, &uploadRefusedError{file: given, code: code, text: fmt.Sprintf(
				"%s: %s can't be used: %s. No file was attached.", tool, quoted(given), err)}
		}
		if file.size > maxUploadBytes {
			return nil, &uploadRefusedError{file: file.resolved, code: "too_large", text: fmt.Sprintf(
				"%s: %s is %d MB, the limit is %d MB. No file was attached.",
				tool, quoted(given), (file.size+1<<20-1)>>20, maxUploadBytes>>20)}
		}
		readable[i] = file
	}
	return readable, nil
}

func readableFile(ctx context.Context, tool string, files fileAccess, given string) (file uploadFile, code string, err error) {
	handle, err := tools.ResolveReadablePath(ctx, files.agentHome, files.restrict, tool, given)
	if err != nil {
		return uploadFile{}, "path_refused", err
	}
	defer handle.Close()
	info, err := handle.Stat()
	if err != nil {
		return uploadFile{}, "not_found", err
	}
	if !info.Mode().IsRegular() {
		return uploadFile{}, "not_a_file", fmt.Errorf("it is not a file")
	}
	resolved, err := handle.RealPath()
	if err != nil {
		return uploadFile{}, "path_refused", err
	}
	return uploadFile{given: given, resolved: resolved, size: info.Size(), changed: info.ModTime()}, "", nil
}

func resolvedPaths(files []uploadFile) []string {
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.resolved
	}
	return paths
}

// ---------------------------------------------------------------------------
// Handing them to the page
// ---------------------------------------------------------------------------

// fileFieldJS runs on an element and says whether files can be put into it.
const fileFieldJS = `function() {
  if (this.localName !== 'input' || this.type !== 'file') return {is: false};
  var labelOf = el => (el.labels && el.labels.length ? el.labels[0].textContent.trim() : '') || el.getAttribute('aria-label');
  var label = labelOf(this), attr = this.getAttribute('name');
  var name = (label || attr || this.id || '').replace(/\s+/g, ' ').trim().slice(0, 80);
  var shared = !label && attr && this.id && Array.from(this.getRootNode().querySelectorAll('input[type=file][name]'))
    .some(el => el !== this && el.getAttribute('name') === attr && !labelOf(el));
  return {is: true, multiple: !!this.multiple, name: name, key: name && JSON.stringify([name, shared ? this.id : ''])};
}`

type fileField struct {
	Is       bool   `json:"is"`
	Multiple bool   `json:"multiple"`
	Name     string `json:"name"`
	Key      string `json:"key"`
}

// putFiles puts files into the element, or into the field whose picker a click
// on it opens. It returns the name of the field and, if nobody can know that the
// page got all of them, a sentence that says so. taken reports that a person acted
// in the tab; the action then ends before its next step. handed refuses a repeat
// once, after the button click if the picker is needed to identify the field.
// act runs when the first input goes out: what the page does before that is
// not caused by the upload.
func putFiles(
	el *foundElement, tool string, files []uploadFile, handed handOvers, taken func() bool, act func(),
) (field, unsure string, err error) {
	var in fileField
	if fieldErr := el.call(fileFieldJS, &in); fieldErr != nil {
		return "", "", fieldErr
	}
	if in.Is {
		return fillFileField(el, tool, el.id, in, files, handed, act, func() error { return goOn(el.ctx, taken) })
	}

	outcome, err := waitElementActionable(el, tool)
	el.hitTest = outcome.HitTest
	if err != nil {
		return "", "", err
	}
	if el.page.parent != nil {
		if _, _, pointErr := el.restingPoint(); pointErr != nil {
			return "", "", pointErr
		}
	}
	picker, release, err := catchFilePicker(el)
	if err != nil {
		return "", "", err
	}
	defer release()
	if stopErr := goOn(el.ctx, taken); stopErr != nil {
		return "", "", stopErr
	}
	el.sent = true
	act()
	if clickErr := chromedp.Do(el.ctx, chromedp.Click(el.name(), el.byObject())); clickErr != nil {
		return "", "", clickErr
	}
	opened, err := picker.wait(el.ctx, filePickerTimeout)
	if err != nil {
		return "", "", err
	}
	if opened == nil || opened.BackendNodeID == 0 {
		return "", "", fmt.Errorf("%s: %s was clicked, but no file picker opened within %d seconds. No file was attached. "+
			"Look at what the click did, then name the file field itself, or use drop: true for a drop area.",
			tool, el.loc, int(filePickerTimeout/time.Second))
	}
	id, err := resolveNode(el.ctx, el.ctx, opened.BackendNodeID, el.page.group)
	if err != nil {
		return "", "", err
	}
	if err := callOn(el.ctx, id, fileFieldJS, &in); err != nil {
		return "", "", err
	}
	in.Multiple = opened.Mode == page.FileChooserOpenedModeSelectMultiple
	return fillFileField(el, tool, id, in, files, handed, act, func() error {
		return stoppedAfter(goOn(el.ctx, taken), "The button was clicked, no file was attached.")
	})
}

// stoppedAfter adds to an action that a person ended what the page got before that.
func stoppedAfter(err error, done string) error {
	var taken *personActedError
	if errors.As(err, &taken) {
		return &personActedError{done: done}
	}
	return err
}

// fillFileField puts the files into the field. mayGoOn is asked right before that.
func fillFileField(
	el *foundElement, tool string, id runtime.RemoteObjectID, in fileField, files []uploadFile, handed handOvers, act func(),
	mayGoOn func() error,
) (field, unsure string, err error) {
	if len(files) > 1 && !in.Multiple {
		return "", "", fmt.Errorf("%s: this field takes one file, %d were given. No file was attached.", tool, len(files))
	}
	if err = mayGoOn(); err != nil {
		return "", "", err
	}
	if again := handed.refusal(el, in.Key, files); again != nil {
		return "", "", again
	}
	act()
	if err = el.ctx.Err(); err != nil {
		return "", "", err
	}
	el.sent = true
	_, err = ask(el.ctx, dom.SetFileInputFiles, dom.SetFileInputFilesParams{Files: resolvedPaths(files), ObjectID: id})
	if !uploadTargetRejected(err) {
		handed.record(el, in.Key, files)
	}
	if err != nil {
		return in.Name, "", err
	}
	unsure, err = checkHandOver(el.ctx, tool, id, files)
	return in.Name, unsure, err
}

// An explicit missing-target reply proves Chrome did not attach the files.
// Cancellation, navigation, or target detachment can follow a hand-over.
func uploadTargetRejected(err error) bool {
	var reply *cdproto.Error
	if !errors.As(err, &reply) {
		return false
	}
	switch reply.Message {
	case "Could not find object with given id", "Could not find node with given id", "No node with given id found",
		"No node found for given backend id", "Node with given id does not belong to the document", "Node is detached from document":
		return true
	default:
		return false
	}
}

// notInFieldError says which files the field of the page does not hold. All of
// them were handed to the page, so it may have received any of them.
type notInFieldError struct{ text string }

func (e *notInFieldError) Error() string { return e.text }

// checkHandOver compares the files that the field holds with those that were put
// into it. Many pages take the files at once and empty the field: then, and when
// the field doesn't answer, nothing is known to be missing, and unsure says so.
func checkHandOver(
	ctx context.Context, tool string, id runtime.RemoteObjectID, files []uploadFile,
) (unsure string, err error) {
	ctx, cancel := context.WithTimeout(ctx, handOverCheckTimeout)
	defer cancel()
	var names []string
	if askErr := callOn(ctx, id, `function() { return Array.from(this.files, function(f) { return f.name; }); }`, &names); askErr != nil {
		return "The field did not answer afterwards, so whether all of them arrived can't be checked.", nil // The files were handed over, see above.
	}
	if len(names) == 0 {
		return "The page has already taken the files over and emptied the field, so whether all of them arrived can't be checked.", nil
	}
	held := map[string]int{}
	for _, name := range names {
		held[norm.NFC.String(name)]++
	}
	var there, missing []string
	for _, f := range files {
		name := norm.NFC.String(filepath.Base(f.resolved))
		if held[name] == 0 {
			missing = append(missing, quoted(f.given))
			continue
		}
		held[name]--
		there = append(there, quoted(f.given))
	}
	if len(missing) == 0 {
		return "", nil
	}
	verb, holds := "is", "none of the files"
	if len(missing) > 1 {
		verb = "are"
	}
	if len(there) > 0 {
		holds = strings.Join(there, ", ")
	}
	return "", &notInFieldError{text: fmt.Sprintf("%s: %s %s not in the file field of the page. The field holds %s. "+
		"The site may already have received what was handed to it.", tool, strings.Join(missing, ", "), verb, holds)}
}

// dropFiles drops files on the element, as if dragged from a folder. act is as for
// putFiles. handed refuses a repeated drop once.
func dropFiles(el *foundElement, files []uploadFile, handed handOvers, taken func() bool, act func()) error {
	x, y, err := el.restingPoint()
	if err != nil {
		return err
	}
	if err = el.checkInView(handed.tool); err != nil {
		return err
	}
	if err = goOn(el.ctx, taken); err != nil {
		return err
	}
	if again := handed.refusal(el, "", files); again != nil {
		return again
	}
	const copyThem = 1 // the operation that a drag from a folder offers
	drag := func(kind input.DispatchDragEventType) error {
		_, err := ask(el.ctx, input.DispatchDragEvent, input.DispatchDragEventParams{
			Type: kind, X: x, Y: y,
			Data: &input.DragData{Items: []*input.DragDataItem{}, Files: resolvedPaths(files), DragOperationsMask: copyThem},
		})
		return err
	}
	over := false // the files are held over the page
	for _, kind := range []input.DispatchDragEventType{
		input.DispatchDragEventTypeDragEnter, input.DispatchDragEventTypeDragOver, input.DispatchDragEventTypeDrop,
	} {
		if err := goOn(el.ctx, taken); err != nil {
			if !over {
				return err
			}
			done := "The files were held over the page and taken away again, none was dropped."
			if cancelErr := drag(input.DispatchDragEventTypeDragCancel); cancelErr != nil {
				logger.WarnCF("browser", "A stopped drop could not be taken back", map[string]any{"error": cancelErr.Error()})
				done = "None of the files was dropped, but the page may still show them as held over it."
			}
			return stoppedAfter(err, done)
		}
		act()
		over = true
		if err := el.ctx.Err(); err != nil {
			return err
		}
		el.sent = kind == input.DispatchDragEventTypeDrop
		err := drag(kind)
		if el.sent && !uploadTargetRejected(err) {
			handed.record(el, "", files)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/library"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/pathsafe"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/testseam"
)

const (
	createImageLog    = "create_image"
	createImageFolder = "images" // in the turn's working folder (FR-23)

	maxStartingPictures      = 4
	maxStartingPicturesBytes = 40 << 20 // all together

	defaultFinishLimit   = 10 * time.Second
	maxDefaultNameLength = 40 // characters of a name made from the description
)

// The instruction for the agent in every failure.
const (
	messageNotSent = "No picture was requested. Tell the user what to do."
	messageNotSet  = messageNotSent + " Settings, Providers, Image model."
	messageSent    = "The picture may already be charged. Do not try again unless the user asks."
)

// CreateImageDeps is what the tool gets from outside.
type CreateImageDeps struct {
	AgentHome  string
	Restrict   bool
	AllowPaths []*regexp.Regexp
	MediaStore media.MediaStore // nil = saved, not registered for the chat

	// MaxPictureBytes limits each starting picture.
	MaxPictureBytes int64

	// Setting returns the chosen image model, nil if none. Asked once per call,
	// so a change of the setting does not touch a running call.
	Setting func() *config.ImageCreationModel
	// Facts returns what is stored about a provider. Asked before the other
	// checks and again right before sending.
	Facts func(provider string) images.ProviderFacts
	// CanChange reports what the last list that loaded says; nil = not known.
	// It makes no request.
	CanChange func(provider, model string) *bool
	// Caller gives the connection. recheck is the last check before sending; it
	// belongs into images.Connection.Recheck.
	Caller func(provider string, recheck func() error) (images.Caller, error)
	// Record counts one valid picture.
	Record ImageRecorder

	// FinishLimit is how long the full check and the counting may take
	// together, from the moment the answer enters the check (FR-37).
	// 0 = 10 seconds.
	FinishLimit time.Duration
}

// ImageRecorder writes the picture entry into the chat record, before the
// picture is saved. It must return when ctx ends (FR-37: checking and counting
// take at most 10 seconds together). An error only means that the picture was
// not counted; the call stays a success (FR-39).
type ImageRecorder func(ctx context.Context, call ImageCall) error

// ImageCall is what is counted for one picture.
type ImageCall struct {
	CallID   string
	Provider string
	Model    string
	Usage    images.Usage // as the provider reported it
}

// ImageFailure is a create_image call without a saved picture. It is in
// ToolResult.Err; read it with errors.As.
//
//nolint:errname // Name fixed by the A1 names document, like generated.ImageFailed.
type ImageFailure struct {
	Kind    images.FailureKind
	Reason  string // the sentence for the person, a row of the spec's "Error lines"
	Message string // the instruction for the agent
}

func (e *ImageFailure) Error() string { return e.Reason }

func imageFailure(kind images.FailureKind, reason, message string) *ToolResult {
	text := reason + " " + message
	if payload, err := ImageFailedPayload(kind, reason, message); err != nil {
		warnStructuredFailureMarshalError("imageFailure", "create_image", ImageFailedCode, err)
	} else {
		text = string(payload)
	}
	return ErrorResult(text).WithError(&ImageFailure{Kind: kind, Reason: reason, Message: message})
}

// CreateImageTool creates a picture, or changes given ones into a new picture,
// and saves it in the turn's working folder.
type CreateImageTool struct {
	BaseTool
	deps CreateImageDeps
	// storeMu guards deps.MediaStore, which SetMediaStore replaces while calls run.
	storeMu sync.RWMutex
}

func NewCreateImageTool(deps CreateImageDeps) *CreateImageTool {
	if deps.FinishLimit <= 0 {
		deps.FinishLimit = defaultFinishLimit
	}
	return &CreateImageTool{deps: deps}
}

func (t *CreateImageTool) Name() string { return "create_image" }
func (t *CreateImageTool) Description() string {
	return "Create a picture from a description, or change up to 4 pictures into a new one. Use this tool for that, not a shell command.\nThe picture is saved as a new file in the folder \"images\"; no file is replaced. Each call can cost the user money, so make one call per picture and do not repeat a call on your own."
}

// LogHiddenArguments keeps the description out of the gateway log (FR-18).
func (t *CreateImageTool) LogHiddenArguments() []string { return []string{"prompt"} }

func (t *CreateImageTool) Scope() ToolScope       { return ScopeGeneral }
func (t *CreateImageTool) Category() ToolCategory { return CategoryFilesystem }

func (t *CreateImageTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"prompt": map[string]any{
				"type":        "string",
				"description": "What the picture shows, or what to change in the starting pictures.",
			},
			"images": map[string]any{
				"type":        "array",
				"items":       map[string]any{"type": "string"},
				"description": "Paths of up to 4 starting pictures (PNG, JPEG or WebP). Leave out to create a new picture.",
			},
			"shape": map[string]any{
				"type":        "string",
				"enum":        imageShapes,
				"description": "Shape of the picture. Default: square.",
			},
			"quality": map[string]any{
				"type":        "string",
				"enum":        imageQualities,
				"description": "Quality of the picture. Default: medium.",
			},
			"name": map[string]any{
				"type":        "string",
				"description": "File name without a folder, for example \"red-boat\". The ending follows the picture's real type.",
			},
		},
		"required": []string{"prompt"},
	}
}

// SetMediaStore gives the tool the store that chat files are registered in.
func (t *CreateImageTool) SetMediaStore(store media.MediaStore) {
	t.storeMu.Lock()
	defer t.storeMu.Unlock()
	t.deps.MediaStore = store
}

// chatStore returns the store this call registers its picture in: the store of
// the turn when the call runs in one (WithTurnMediaStore), otherwise the store
// the tool was given. It is asked once, at the start of a call.
func (t *CreateImageTool) chatStore(ctx context.Context) media.MediaStore {
	if store := TurnMediaStore(ctx); store != nil {
		return store
	}
	t.storeMu.RLock()
	defer t.storeMu.RUnlock()
	return t.deps.MediaStore
}

// Execute checks everything that can be checked, sends at most one request and
// saves the picture.
func (t *CreateImageTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	store := t.chatStore(ctx)
	picture, refusal := t.requestPicture(ctx, args)
	if refusal != nil {
		return refusal
	}
	defer picture.folder.Close()
	return t.finish(ctx, store, picture, true)
}

// A returned picture owns its folder until the one finisher has saved it.
// The provider body does not allocate a name, record usage or publish media.
type requestedPicture struct {
	folder          *PathHandle
	checked         *pictureInfo
	limit           time.Time
	receivedAt      time.Time
	asked           imageArgs
	provider, model string
	answer          images.Result
}

func (t *CreateImageTool) requestPicture(ctx context.Context, args map[string]any) (*requestedPicture, *ToolResult) {
	asked, err := parseImageArgs(args)
	if err != nil {
		return nil, ErrorResult(err.Error())
	}

	choice := t.deps.Setting()
	if choice.IsZero() {
		return nil, imageFailure(images.KindNotSetUp, "I can't make pictures yet: no image model is chosen.", messageNotSet)
	}
	provider, model := choice.Provider, choice.Model
	if refusal := t.refuseUnsupported(provider); refusal != nil {
		return nil, refusal
	}
	if ferr := t.checkFacts(provider); ferr != nil {
		return nil, callerFailure(provider, ferr)
	}
	if len(asked.paths) > 0 {
		if can := t.deps.CanChange(provider, model); can != nil && !*can {
			return nil, imageFailure(images.KindNotSetUp,
				model+" can only create pictures, not change them. Choose another image model.", messageNotSet)
		}
	}

	checked, refusal := t.checkStartingPictures(ctx, asked.paths)
	if refusal != nil {
		return nil, refusal
	}
	if refusal = t.checkStartingSizes(provider, checked); refusal != nil {
		return nil, refusal
	}
	inputs, refusal := t.readStartingPictures(ctx, checked)
	if refusal != nil {
		return nil, refusal
	}

	folder, err := t.openFolder(ctx)
	if err != nil {
		logger.WarnCF(createImageLog, "the folder for pictures can't be used",
			map[string]any{"call_id": ToolCallID(ctx), "error": err.Error()})
		return nil, imageFailure(images.KindOther,
			"I can't save files in this folder, so I didn't ask for a picture. Check that the folder can be written to.",
			messageNotSent)
	}
	transferred := false
	defer func() {
		if !transferred {
			folder.Close()
		}
	}()

	// The connection runs the full check of the picture before it logs the
	// end of the call, and finish takes over what the check found. The one
	// limit for checking and counting starts when the answer enters the check.
	var made *pictureInfo
	var limit time.Time
	sending := images.WithPictureCheck(ctx, func(data []byte) error {
		limit = time.Now().Add(t.deps.FinishLimit)
		info, cerr := checkCreatedPicture(data)
		if cerr == nil {
			made = &info
		}
		return cerr
	})
	answer, refusal := t.request(sending, provider, images.Request{
		Prompt: asked.prompt, Images: inputs, Shape: asked.shape, Quality: asked.quality,
		Model: model, CallID: ToolCallID(ctx),
	})
	if refusal != nil {
		return nil, refusal
	}
	transferred = true
	return &requestedPicture{
		folder: folder, checked: made, limit: limit, receivedAt: time.Now(),
		asked: asked, provider: provider, model: model, answer: answer,
	}, nil
}

// refuseUnsupported refuses a stored connection whose provider has no picture
// support (S-44): a pair written by hand past the checks of the setting. In
// the order of images.CheckSetting, a provider that is not set up any more
// comes first and keeps the sentence of checkFacts. The stored facts are read
// here only for a provider without picture support. The provider is named as
// in callerFailure: by its sentence name if it has one, else by its stored id,
// which is all a provider without an offer has.
func (t *CreateImageTool) refuseUnsupported(provider string) *ToolResult {
	if _, offered := images.OfferFor(provider); offered || !t.deps.Facts(provider).Configured {
		return nil
	}
	return imageFailure(images.KindNotSetUp,
		"I can't make pictures with "+provider+": it doesn't offer image models.", messageNotSet)
}

// checkFacts returns the refusal that the stored facts about provider give, or
// nil. It is used before all other checks and as the last check before sending.
func (t *CreateImageTool) checkFacts(provider string) *images.Error {
	state, reason := images.SettingState(provider, t.deps.Facts(provider))
	if state == "ready" {
		return nil
	}
	switch reason {
	case "not_connected":
		return images.NewError(images.CaseSignedOut, 0, "")
	case "address_changed":
		return images.NewError(images.CaseOwnAddress, 0, "")
	default:
		return images.NewError(images.CaseProviderRemoved, 0, "")
	}
}

// openFolder gives the folder the picture goes into, after proving that a file
// can be written there.
func (t *CreateImageTool) openFolder(ctx context.Context) (*PathHandle, error) {
	policy, err := ResolveTurnFSPolicy(ctx, t.deps.AgentHome, t.deps.Restrict)
	if err != nil {
		return nil, err
	}
	folder, err := resolveAutoCheckedPath(ctx, policy, t.Name(), FSOpWrite, createImageFolder, nil, fspolicy.PathGrantAccessWrite)
	if err != nil {
		return nil, err
	}
	if err := folder.CheckWritable(); err != nil {
		folder.Close()
		return nil, err
	}
	return folder, nil
}

// request sends the one request. The second value is the refusal, nil if the
// complete answer is there.
func (t *CreateImageTool) request(ctx context.Context, provider string, r images.Request) (images.Result, *ToolResult) {
	caller, err := t.deps.Caller(provider, func() error {
		if ferr := t.checkFacts(provider); ferr != nil {
			return ferr // never as a nil *images.Error inside a non-nil error
		}
		return nil
	})
	untyped := images.CaseNotReached // no connection, so nothing was sent
	connected := err == nil
	var answer images.Result
	if connected {
		untyped = images.CaseDropped // not known whether it was sent
		answer, err = caller.Create(ctx, r)
	}
	if err == nil {
		return answer, nil
	}

	var failure *images.Error
	typed := errors.As(err, &failure)
	if !typed {
		if connected && errors.Is(err, context.Canceled) {
			return images.Result{}, ErrorResult("Stopped. The picture may still be charged.").WithError(err)
		}
		failure = images.NewError(untyped, 0, err.Error())
	}
	// Create logs its own *images.Error; a second line would repeat it (FR-18).
	if !connected || !typed {
		logger.WarnCF(createImageLog, "no picture from the provider", map[string]any{
			"call_id": r.CallID, "connection": provider, "outcome": string(failure.Case),
			"status": failure.Status, "provider_text": failure.ProviderTextForLog(),
		})
	}
	return images.Result{}, callerFailure(provider, failure)
}

// checkCreatedPicture is the full check of a picture a provider sent.
func checkCreatedPicture(data []byte) (pictureInfo, error) {
	return checkPicture(data, "png", "jpeg", "webp")
}

// finish counts and saves the picture. checked is what the full check found
// when the connection ran it, and limit the time that check and counting have
// together; a connection that did not run it leaves nil and no time, and the
// check runs here with a limit from now. Counting gets what the check left of
// the limit. After the limit the picture is not counted, and it is still
// saved. Stop no longer counts here: the picture is paid for (FR-37).
func (t *CreateImageTool) finish(
	ctx context.Context, store media.MediaStore, response *requestedPicture, show bool,
) *ToolResult {
	folder, checked, limit := response.folder, response.checked, response.limit
	asked, provider, model, answer := response.asked, response.provider, response.model, response.answer
	if limit.IsZero() {
		limit = time.Now().Add(t.deps.FinishLimit)
	}
	ctx, cancel := context.WithDeadline(context.WithoutCancel(ctx), limit)
	defer cancel()
	callID := ToolCallID(ctx)
	warn := func(message string, err error) {
		logger.WarnCF(createImageLog, message, map[string]any{"call_id": callID, "error": err.Error()})
	}

	var picture pictureInfo
	var err error
	if checked != nil {
		picture = *checked
	} else if picture, err = checkCreatedPicture(answer.Data); err != nil {
		warn("the provider's picture can't be used", err)
		return callerFailure(provider, images.NewError(images.CaseNoUsablePicture, 0, ""))
	}

	err = t.deps.Record(ctx, ImageCall{CallID: callID, Provider: provider, Model: model, Usage: answer.Usage})
	switch {
	case errors.Is(err, session.ErrImageCallOutcomeUnknown):
		// The count is being written. How it ends is in the log of the store,
		// under this call id.
		warn("it is not known yet whether the picture was counted", err)
	case err != nil:
		warn("the picture was not counted", err)
	}

	// An error about the file can name its path. When the name was made from
	// the description, the line says only what kind of error it was.
	warnFile := warn
	if asked.name.fromPrompt {
		warnFile = func(message string, err error) {
			logger.WarnCF(createImageLog, message, map[string]any{"call_id": callID, "cause": fileFailureKind(err)})
		}
	}
	fileName, savedAs := asked.name.forFormat(picture.Format)
	testseam.BeforePictureSave(callID)
	fileName, err = t.savePictureFile(ctx, folder, fileName, answer.Data)
	if err != nil {
		logPictureNotSaved(callID, asked.name.fromPrompt, err)
		return imageFailure(images.KindOther,
			"The picture was made and may be charged, but I couldn't save it.", messageSent)
	}

	if !show {
		return nil // accounting and the file survive; no media is registered
	}

	created := &generated.CreateImageResult{Path: createImageFolder + "/" + fileName, SavedAs: savedAs}
	var refs []string
	link := ""
	if realFolder, rerr := folder.RealPath(); rerr != nil {
		warnFile("the saved picture can't be shown", rerr)
	} else {
		realPath := filepath.Join(realFolder, fileName)
		created.LibraryRef = pictureLibraryRef(ctx, realPath)
		if ref := created.LibraryRef; ref != nil {
			// The ready-made link line of every file tool, so that the agent
			// writes no link of its own for the picture. It is made from the
			// reference: a second lookup could use another workspace.
			link = linkLineAt(ctx, ref.WorkspaceId, ref.Path)
		}
		if ref, merr := registerPicture(ctx, store, realPath, fileName); merr != nil {
			warnFile("the saved picture can't be shown", merr)
		} else {
			refs = []string{ref}
		}
	}

	result := NewToolResult(withLinkLine(savedPictureText(created, picture, asked.shape), link))
	result.CreatedPicture = created
	result.Media = refs
	return result
}

// logPictureNotSaved writes the line for a picture that could not be saved. A
// failed write whose unfinished file could not be removed either is named as
// two outcomes, so that the line shows that a file was left in the folder.
// kindsOnly is set when the file name was made from the description: the line
// then says only what kind each error was, never its text, which can name the
// path.
func logPictureNotSaved(callID string, kindsOnly bool, err error) {
	message, fields := "the picture was not saved", map[string]any{"call_id": callID}
	writeErr := err
	var left *UnfinishedFileError
	if errors.As(err, &left) {
		message = "the picture was not saved, and the unfinished file could not be removed"
		writeErr = left.Write
		fields["cleanup_cause"] = fileFailureKind(left.Cleanup)
		if !kindsOnly {
			fields["cleanup_error"] = left.Cleanup.Error()
		}
	}
	if kindsOnly {
		fields["cause"] = fileFailureKind(writeErr)
	} else {
		fields["error"] = writeErr.Error()
	}
	logger.WarnCF(createImageLog, message, fields)
}

// registerPicture registers the saved file for the chat in store, the store the
// call took at its start.
func registerPicture(ctx context.Context, store media.MediaStore, realPath, fileName string) (string, error) {
	channel, chatID := ToolChannel(ctx), ToolChatID(ctx)
	if store == nil || channel == "" || chatID == "" {
		return "", errors.New("this turn has no chat to show a file in")
	}
	return registerChatFile(store, chatFile{
		Path: realPath, Filename: fileName, Source: "tool:create_image", Channel: channel, ChatID: chatID,
	})
}

// pictureLibraryRef returns the Library address of the file, nil if it is in no
// Library.
func pictureLibraryRef(ctx context.Context, realPath string) *generated.LibraryRef {
	home := config.OmnipusHomeDir()
	ref := library.ResolveHostPath(library.ResolveScope{
		Home: home, WorkspaceID: turnMountWorkspaceID(ctx, home),
	}, realPath)
	if !ref.InLibrary() {
		return nil
	}
	if _, ok := library.EncodeLibraryLink(ref.WorkspaceID, ref.Rel); !ok {
		return nil
	}
	return &generated.LibraryRef{WorkspaceId: ref.WorkspaceID, Path: ref.Rel}
}

// savedPictureText is the text for the agent. It says nothing about showing:
// that is only known after sending.
func savedPictureText(created *generated.CreateImageResult, picture pictureInfo, shape string) string {
	lines := []string{"Saved as " + created.Path + "."}
	if created.SavedAs != nil {
		lines = append(lines, fmt.Sprintf("The provider sent a %s, so the file ends in %s.",
			*created.SavedAs, filepath.Ext(created.Path)))
	}
	if shapeOf(picture.Width, picture.Height) != shape {
		lines = append(lines, fmt.Sprintf("The picture is %d × %d, not %s.", picture.Width, picture.Height, shape))
	}
	if created.LibraryRef == nil {
		lines = append(lines, "This folder is not in a Library, so the user can't open the picture there.")
	}
	return strings.Join(lines, "\n")
}

// shapeOf calls a picture square if its sides differ by at most 5 percent of the
// longer side (FR-13).
func shapeOf(width, height int) string {
	longer, shorter := max(width, height), min(width, height)
	switch {
	case (longer-shorter)*20 <= longer:
		return "square"
	case width > height:
		return "landscape"
	default:
		return "portrait"
	}
}

// ── Starting pictures ───────────────────────────────────────────────────────

// startingPicture is one path that passed the check, not yet read.
type startingPicture struct {
	path string      // as the agent gave it
	info os.FileInfo // the file at the time of the check
}

// checkStartingPictures checks number and access. It reads no content.
// The second value is the refusal, nil if all may be read.
func (t *CreateImageTool) checkStartingPictures(ctx context.Context, paths []string) ([]startingPicture, *ToolResult) {
	if len(paths) > maxStartingPictures {
		return nil, startingPicturesFailure(fmt.Sprintf("at most %d are possible", maxStartingPictures))
	}
	var checked []startingPicture
	for i, path := range paths {
		file, info, refusal := t.openStartingPicture(ctx, path, i, len(paths))
		if refusal != nil {
			return nil, refusal
		}
		file.Close()
		checked = append(checked, startingPicture{path: path, info: info})
	}
	return checked, nil
}

// checkStartingSizes refuses pictures above our limits or the provider's own,
// whichever is smaller. nil = all may be read.
func (t *CreateImageTool) checkStartingSizes(provider string, checked []startingPicture) *ToolResult {
	each, together := t.deps.MaxPictureBytes, int64(maxStartingPicturesBytes)
	if offer, ok := images.OfferFor(provider); ok {
		if offer.MaxInputBytes > 0 {
			each = min(each, offer.MaxInputBytes)
		}
		if offer.MaxAllInputsBytes > 0 {
			together = min(together, offer.MaxAllInputsBytes)
		}
	}
	var total int64
	for i, picture := range checked {
		size := picture.info.Size()
		if size > each {
			return startingPictureFailure(i, len(checked), "it is larger than "+megabytes(each))
		}
		total += size
	}
	if total > together {
		return startingPicturesFailure("together they are larger than " + megabytes(together))
	}
	return nil
}

// readStartingPictures resolves each path again, reads it and looks at its type.
// A path that now leads to another file, or a file that changed, is refused, so
// the limits of the check hold for what is read.
func (t *CreateImageTool) readStartingPictures(ctx context.Context, checked []startingPicture) ([]images.Input, *ToolResult) {
	var inputs []images.Input
	for i, picture := range checked {
		file, now, refusal := t.openStartingPicture(ctx, picture.path, i, len(checked))
		if refusal != nil {
			return nil, refusal
		}
		size := picture.info.Size()
		if !os.SameFile(picture.info, now) || now.Size() != size || !now.ModTime().Equal(picture.info.ModTime()) {
			file.Close()
			return nil, cantOpen(ctx, i, len(checked), errors.New("the file changed after it was checked"))
		}
		data, err := io.ReadAll(io.LimitReader(file, size+1))
		file.Close()
		if err == nil && int64(len(data)) != size {
			err = errors.New("the file changed while it was read")
		}
		if err != nil {
			return nil, cantOpen(ctx, i, len(checked), err)
		}
		mimeType := http.DetectContentType(data)
		if !slices.Contains([]string{"image/png", "image/jpeg", "image/webp"}, mimeType) {
			return nil, startingPictureFailure(i, len(checked), "it is not a PNG, JPEG or WebP picture")
		}
		inputs = append(inputs, images.Input{Data: data, MIMEType: mimeType})
	}
	return inputs, nil
}

// openStartingPicture opens one path under send_file's rules: the picture goes to
// somebody outside.
func (t *CreateImageTool) openStartingPicture(
	ctx context.Context, path string, index, count int,
) (fs.File, os.FileInfo, *ToolResult) {
	policy, err := ResolveTurnFSPolicy(ctx, t.deps.AgentHome, t.deps.Restrict)
	if err != nil {
		return nil, nil, ErrorResult(fmt.Sprintf("failed to resolve filesystem policy: %v", err))
	}
	handle, err := resolveAutoCheckedPath(ctx, policy, t.Name(), FSOpSend, path, t.deps.AllowPaths, fspolicy.PathGrantAccessRead)
	if err != nil {
		return nil, nil, PermissionDeniedResult(t.Name(), err, err.Error())
	}
	defer handle.Close()
	file, err := handle.OpenRegularNonBlocking()
	if err != nil {
		return nil, nil, cantOpen(ctx, index, count, err)
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, nil, cantOpen(ctx, index, count, err)
	}
	return file, info, nil
}

// cantOpen is the refusal of a file that can't be used at all. The cause is for
// the log only.
func cantOpen(ctx context.Context, index, count int, cause error) *ToolResult {
	logger.WarnCF(createImageLog, "a starting picture can't be opened",
		map[string]any{"call_id": ToolCallID(ctx), "number": index + 1, "error": cause.Error()})
	return startingPictureFailure(index, count, "the file can't be opened")
}

func startingPictureFailure(index, count int, why string) *ToolResult {
	which := "the starting picture"
	if count > 1 {
		which = fmt.Sprintf("starting picture %d", index+1)
	}
	return imageFailure(images.KindOther, fmt.Sprintf("I can't use %s: %s.", which, why), messageNotSent)
}

func startingPicturesFailure(why string) *ToolResult {
	return imageFailure(images.KindOther, fmt.Sprintf("I can't use the starting pictures: %s.", why), messageNotSent)
}

// megabytes writes a limit like "20 MB", with one decimal if it is not whole.
func megabytes(n int64) string {
	return strings.TrimSuffix(strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64), ".0") + " MB"
}

// ── The provider's failures ─────────────────────────────────────────────────

// callerFailure turns the case of a picture request into the row of the spec's
// "Error lines". The provider's own text and the status are never part of it.
func callerFailure(provider string, failure *images.Error) *ToolResult {
	name := provider
	if offer, ok := images.OfferFor(provider); ok {
		name = offer.Name
	}
	kind := failure.Kind()
	message := messageSent
	switch failure.Case {
	case images.CaseProviderRemoved, images.CaseOwnAddress, images.CaseSignedOut, images.CaseNotReached:
		message = messageNotSent
	case images.CaseSignInEnded:
		if failure.Status == 0 {
			message = messageNotSent
		}
	}
	if kind == images.KindNotSetUp {
		message = messageNotSet
	}
	return imageFailure(kind, callerReason(name, failure.Case), message)
}

func callerReason(name string, failure images.FailureCase) string {
	switch failure {
	case images.CaseProviderRemoved:
		return "I can't make pictures with " + name + ": it is no longer connected."
	case images.CaseOwnAddress:
		return "I can't make pictures with " + name + ": it uses its own address, and pictures only work with the original one."
	case images.CaseSignedOut:
		return name + " is signed out in Omnipus, so no picture was made. Sign in or enter the key again."
	case images.CaseSignInEnded:
		return "Your " + name + " sign-in has ended, so I can't make pictures. Sign in again."
	case images.CaseKeyRejected:
		return name + " did not accept the saved key, so I can't make pictures. Enter a new key."
	case images.CaseOutOfCredit:
		return name + " says your account is out of credit. Top it up, or choose another image model."
	case images.CasePlanUsedUp:
		return "Your " + name + " plan has no pictures left for now. Wait, or choose another image model."
	case images.CaseContentRules:
		return name + " declined this picture because of its content rules. Describe it differently and ask again."
	case images.CaseNotReached:
		return "I can't reach " + name + ", so no picture was made. Check your network or proxy."
	case images.CaseDropped:
		return "The connection to " + name + " dropped before the picture arrived. It may have been charged, so I didn't try again."
	case images.CaseTimeout:
		return "The complete picture from " + name + " did not arrive within 11 minutes. It may have been charged, so I didn't try again."
	case images.CaseTooManyRequests:
		return name + " is getting too many requests right now. Wait a moment, then ask again."
	case images.CaseNoUsablePicture:
		return name + " did not send a usable picture. It may have been charged, so I didn't try again."
	default: // CaseProviderError
		return name + " answered with an error. The picture may have been charged, so I didn't try again."
	}
}

// ── Parameters ──────────────────────────────────────────────────────────────

var (
	imageShapes    = []string{"square", "landscape", "portrait"}
	imageQualities = []string{"low", "medium", "high"}
)

type imageArgs struct {
	prompt  string
	paths   []string
	shape   string
	quality string
	name    pictureName
}

// parseImageArgs checks the parameters and fills in the defaults. An error is
// for the agent, which can correct the call.
func parseImageArgs(args map[string]any) (imageArgs, error) {
	var a imageArgs
	var err error
	if a.prompt, err = textArg(args, "prompt"); err != nil {
		return a, err
	}
	if strings.TrimSpace(a.prompt) == "" {
		return a, errors.New("prompt is required")
	}
	if a.paths, err = pathsArg(args, "images"); err != nil {
		return a, err
	}
	if a.shape, err = choiceArg(args, "shape", "square", imageShapes); err != nil {
		return a, err
	}
	if a.quality, err = choiceArg(args, "quality", "medium", imageQualities); err != nil {
		return a, err
	}
	name, err := textArg(args, "name")
	if err != nil {
		return a, err
	}
	a.name, err = parsePictureName(name, a.prompt)
	return a, err
}

func textArg(args map[string]any, key string) (string, error) {
	value, given := args[key]
	if !given || value == nil {
		return "", nil
	}
	text, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%s must be text", key)
	}
	return text, nil
}

func choiceArg(args map[string]any, key, fallback string, allowed []string) (string, error) {
	if args[key] == nil {
		return fallback, nil
	}
	text, err := textArg(args, key)
	if err != nil || !slices.Contains(allowed, text) {
		return "", fmt.Errorf("%s must be one of: %s", key, strings.Join(allowed, ", "))
	}
	return text, nil
}

func pathsArg(args map[string]any, key string) ([]string, error) {
	var paths []string
	switch list := args[key].(type) {
	case nil:
	case []string:
		paths = list
	case []any:
		for _, value := range list {
			path, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("%s must be a list of file paths", key)
			}
			paths = append(paths, path)
		}
	default:
		return nil, fmt.Errorf("%s must be a list of file paths", key)
	}
	if slices.ContainsFunc(paths, func(path string) bool { return strings.TrimSpace(path) == "" }) {
		return nil, fmt.Errorf("%s must not contain an empty path", key)
	}
	return paths, nil
}

// pictureName is the asked name, split at a picture ending. Another ending
// belongs to stem.
type pictureName struct {
	stem   string
	ending string // as written, e.g. ".PNG"; "" = none asked
	// fromPrompt says that stem was made from the description, so the name
	// holds words of the person and goes into no log line (FR-18).
	fromPrompt bool
}

// pictureEndings are the endings that count as one, by the format they fit. The
// first one is used for a new ending.
var pictureEndings = map[string][]string{
	"png":  {".png"},
	"jpeg": {".jpg", ".jpeg"},
	"webp": {".webp"},
}

var pictureFormatNames = map[string]string{"png": "PNG", "jpeg": "JPEG", "webp": "WebP"}

func parsePictureName(name, prompt string) (pictureName, error) {
	if strings.TrimSpace(name) == "" {
		return pictureName{stem: nameFromPrompt(prompt), fromPrompt: true}, nil
	}
	if err := validateNewFileName(name); err != nil {
		return pictureName{}, err
	}
	ending := filepath.Ext(name)
	for _, endings := range pictureEndings {
		if !slices.Contains(endings, strings.ToLower(ending)) {
			continue
		}
		stem := strings.TrimSuffix(name, ending)
		if stem == "" {
			return pictureName{}, errors.New("invalid file name: only an ending")
		}
		return pictureName{stem: stem, ending: ending}, nil
	}
	return pictureName{stem: name}, nil
}

// forFormat returns the file name for the picture's real format. savedAs names
// the format if another ending was asked.
func (n pictureName) forFormat(format string) (fileName string, savedAs *string) {
	endings := pictureEndings[format]
	if n.ending != "" {
		if slices.Contains(endings, strings.ToLower(n.ending)) {
			return n.stem + n.ending, nil
		}
		label := pictureFormatNames[format]
		savedAs = &label
	}
	return n.stem + endings[0], savedAs
}

// nameFromPrompt makes a name from the description: lower case, hyphens, at most
// 40 characters; "picture" if nothing usable is left.
func nameFromPrompt(prompt string) string {
	words := strings.FieldsFunc(strings.ToLower(prompt), func(r rune) bool {
		return !unicode.In(r, unicode.Letter, unicode.Digit, unicode.Mark)
	})
	name := []rune(strings.Join(words, "-"))
	stem := strings.TrimRight(string(name[:min(len(name), maxDefaultNameLength)]), "-")
	if stem == "" || pathsafe.SanitizeRules.IsReservedDeviceName(stem) {
		return "picture"
	}
	return stem
}

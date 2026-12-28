package browser

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// --- browser_screenshot (US-5) ---

type ScreenshotTool struct {
	tools.BaseTool
	// browserAudit receives the registry's audit logger for per-call records.
	browserAudit

	res ManagerResolver
	// agentHome and restrict decide, as for the agent's file tools, where the files
	// go: into the working folder of the turn.
	agentHome string
	restrict  bool
}

func (t *ScreenshotTool) Name() string                 { return "browser_screenshot" }
func (t *ScreenshotTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *ScreenshotTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *ScreenshotTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": withRoleNameParams(map[string]any{
			"selector":  map[string]any{"type": "string", "description": "CSS selector (:has-text / :text-is may end it)."},
			"text":      map[string]any{"type": "string", "description": "Visible words (case-insensitive)."},
			"area":      map[string]any{"type": "string", "enum": []string{pictureOfPage, pictureOfView, pictureOfElement}, "default": pictureOfPage},
			"format":    map[string]any{"type": "string", "enum": []string{"jpeg", "pdf"}, "default": "jpeg"},
			"paper":     map[string]any{"type": "string", "enum": []string{"A4", "Letter"}, "default": defaultPaper},
			"landscape": map[string]any{"type": "boolean"},
			"record":    map[string]any{"type": "string", "enum": []string{"start", "stop"}},
			"video":     map[string]any{"type": "boolean"},
		}),
	}
}

// screenshotCall is what one call asks for.
type screenshotCall struct {
	loc       Locator
	area      string
	pdf       bool
	paper     string
	landscape bool
	record    string
	video     bool
}

// parse reads the options and refuses those that do not go together.
func (t *ScreenshotTool) parse(args map[string]any) (screenshotCall, *tools.ToolResult) {
	loc, err := parseLocatorArgs(t.Name(), args, true)
	if err != nil {
		return screenshotCall{}, tools.ErrorResult(err.Error())
	}
	c := screenshotCall{loc: loc, area: pictureOfPage, paper: defaultPaper}
	if area, _ := args["area"].(string); area != "" {
		c.area = area
	}
	if paper, _ := args["paper"].(string); paper != "" {
		c.paper = paper
	}
	format, _ := args["format"].(string)
	c.pdf = format == "pdf"
	c.landscape, _ = args["landscape"].(bool)
	c.record, _ = args["record"].(string)
	c.video, _ = args["video"].(bool)

	// A default that the agent wrote out asks for nothing, so it excludes nothing.
	shape := "" // the first option about paper
	switch {
	case c.paper != defaultPaper:
		shape = "paper"
	case c.landscape:
		shape = "landscape"
	}
	locator := ""
	switch {
	case loc.Selector != "":
		locator = "selector"
	case loc.Text != "":
		locator = "text"
	case loc.Role != "":
		locator = "role"
	case loc.Name != "":
		locator = "name"
	case loc.Frame != "":
		locator = "frame"
	}
	area := fmt.Sprintf("area %q", c.area)
	exclude := func(first, second string) (screenshotCall, *tools.ToolResult) {
		return c, optionsExclude(t.Name(), first, second)
	}
	switch {
	case c.record != "" && c.area != pictureOfPage:
		return exclude("record", area)
	case c.record != "" && c.pdf:
		return exclude("record", `format "pdf"`)
	case c.record != "" && shape != "":
		return exclude("record", shape)
	case c.record != "" && locator != "":
		return exclude("record", locator)
	case c.video && c.record == "stop":
		return exclude(`record "stop"`, "video")
	case c.video && c.record == "":
		return c, tools.ErrorResult(t.Name() + `: video needs record: "start". Nothing was done.`)
	case c.pdf && c.area != pictureOfPage:
		return exclude(`format "pdf"`, area)
	case c.pdf && locator != "":
		return exclude(`format "pdf"`, locator)
	case !c.pdf && shape != "":
		return exclude(shape, `format "jpeg"`)
	case c.area == pictureOfElement && loc.empty():
		return c, tools.ErrorResult(t.Name() + `: area "element" needs a selector, text, or role with name.`)
	case c.area != pictureOfElement && locator != "":
		return exclude(locator, area)
	}
	return c, nil
}

// screenshotFilename is the name of a picture in the working folder. The agent
// can't choose it.
func screenshotFilename() string {
	return fmt.Sprintf("omnipus-screenshot-%d.jpg", time.Now().UnixMilli())
}

var _ tools.AutoApproveClassifier = (*ScreenshotTool)(nil)

// AutoApproveVerdict lets a call run without a question when its files go into the
// workspace or a mounted folder (ADR-092). saveInWorkFolder checks that again when
// it writes.
func (t *ScreenshotTool) AutoApproveVerdict(ctx context.Context, args map[string]any) tools.AutoVerdict {
	file := screenshotFilename()
	if format, _ := args["format"].(string); format == "pdf" {
		file = pdfFilename()
	}
	if record, _ := args["record"].(string); record != "" {
		file = recordingsFolder
	}
	pinned, ok, reason := tools.AutoWorkspacePath(
		ctx, t.agentHome, t.restrict, t.Name(), tools.FSOpWrite,
		file, nil, fspolicy.PathGrantAccessWrite,
	)
	if !ok {
		return tools.AutoVerdict{Run: false, Class: tools.AutoVerdictClassAsks, Reason: reason}
	}
	return tools.AutoVerdict{
		Run:    true,
		Class:  tools.AutoVerdictClassRunsIfArgs,
		Reason: "screenshot destination resolves inside the workspace or a mount",
		Paths:  []tools.PinnedPath{pinned},
	}
}

func (t *ScreenshotTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	call, refusal := t.parse(args)
	if refusal != nil {
		return refusal
	}
	scope, failure := resolveTurnScope(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	mgr, sid := scope.mgr, scope.sid
	// The human-control check comes before anything is saved, and again
	// before anything is handed over.
	if result := controlledResult(ctx, mgr, scope.key, scope.owner, t.Name(), &t.browserAudit); result != nil {
		return result
	}
	// The pool never closes a browser in which a call runs.
	defer mgr.EnterCall()()
	scope.files = fileAccess{agentHome: t.agentHome, restrict: t.restrict}

	switch call.record {
	case "start":
		rec, notStarted := startRecording(ctx, scope, t.auditLogger(), call.video)
		if notStarted != nil {
			return notStarted
		}
		return jsonResult(map[string]any{"success": true, "recording": rec.place, "video": call.video})
	case "stop":
		return stopRecording(ctx, scope)
	}

	tab, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", t.Name(), err))
	}
	c, cancel := startTabCall(mgr, ctx, tab, mgr.PageTimeout())
	defer cancel()

	now, err := waitUntilLoaded(c.call)
	if err != nil {
		return t.failed(ctx, scope, c, Locator{}, now.URL, err)
	}
	result := map[string]any{"url": now.URL, "title": now.Title}
	if !now.loaded() {
		result["loading"] = true
		result["note"] = fmt.Sprintf("The page had not finished loading after %d seconds. This is what it showed then.",
			int(pageLoadWait/time.Second))
	}

	var data []byte
	var element Locator
	name := screenshotFilename()
	switch {
	case call.pdf:
		name = pdfFilename()
		data, result["pages"], err = printPage(c.call, t.Name(), call.paper, call.landscape)
	case call.area == pictureOfElement:
		element = call.loc
		var whole bool
		err = onElement(c, t.Name(), call.loc, lookToAct, false, func(el *foundElement) (err error) {
			el.addPlace(result)
			data, whole, err = el.pictureOf(c.call)
			return err
		})
		if err == nil && !whole {
			result["part"] = "Only the part of the element that the embedded page around it shows."
		}
	default:
		data, err = takePicture(c.call, nil, call.area == pictureOfPage)
	}
	if err != nil {
		return t.failed(ctx, scope, c, element, now.URL, err)
	}
	// A person took the wheel meanwhile: the picture may show what they do.
	if refused := controlledResult(ctx, mgr, scope.key, scope.owner, t.Name(), &t.browserAudit); refused != nil {
		return refused
	}

	path, refusal := saveInWorkFolder(ctx, t.Name(), scope.files, name, data)
	if refusal != nil {
		return refusal
	}
	result["path"] = path
	if call.pdf {
		result["size_bytes"] = len(data)
	} else {
		// The registry takes the picture out of the text and hands it on as one.
		result["picture"] = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)
	}
	out := jsonResult(result)
	out.ArtifactTags = []string{fmt.Sprintf("[file:%s]", path)}
	return out
}

// failed says why there is no picture. An interruption comes first: the browser only says
// that it could not draw. loc is empty unless the picture is of an element.
func (t *ScreenshotTool) failed(ctx context.Context, scope turnScope, c tabCall, loc Locator, address string, err error,
) *tools.ToolResult {
	if taken := controlledResult(ctx, scope.mgr, scope.key, scope.owner, t.Name(), &t.browserAudit); taken != nil {
		return taken
	}
	if closedInChrome(ctx, c.tab) {
		if scope.owner.IsTurn() {
			return tools.ErrorResult(ownTabGoneMessage(t.Name(), address))
		}
		return tools.ErrorResult(t.Name() + ": the tab was closed before it was finished, so nothing was saved. " +
			"Look at the open tabs with browser_list_tabs.")
	}
	if loc != (Locator{}) {
		return tools.ErrorResult(readError(c, scope.sid, t.Name(), loc, err, true))
	}
	if routed, ok := dialogAwareTimeout(scope.mgr, scope.sid, t.Name(), err); ok {
		return tools.ErrorResult(routed.Error())
	}
	if text := err.Error(); strings.HasPrefix(text, t.Name()+":") {
		return tools.ErrorResult(text)
	}
	return tools.ErrorResult(fmt.Sprintf("%s: the browser could not draw the page, so nothing was saved: %s", t.Name(), err))
}

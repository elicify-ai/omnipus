package browser

// captcha.go: checks that a person is there. The agent doesn't solve them: it
// stops and asks the person to answer it in the browser. Only the known kinds count. A page
// with any other check is a normal page.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/chromedp/cdproto/runtime"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// checkState says how a check stands in the way.
type checkState int

const (
	checkNone checkState = iota
	// checkHidden runs without a task, but it can open a puzzle after a click.
	checkHidden
	// checkInForm is a visible check box among other things on the page.
	checkInForm
	// checkPuzzle is an open puzzle.
	checkPuzzle
	// checkWholePage leaves nothing else to do on the page.
	checkWholePage
)

// personCheck is a check that a person is there.
type personCheck struct {
	kind  string
	state checkState
}

const (
	kindReCAPTCHA  = "reCAPTCHA"
	kindHCaptcha   = "hCaptcha"
	kindCloudflare = "Cloudflare"
	kindArkose     = "Arkose"
	kindGeeTest    = "GeeTest"
	kindDataDome   = "DataDome"
)

const (
	// puzzleWait is how long a click on a page with a check waits for a puzzle to
	// open. Many sites run a hidden check on every page, so it is short. A puzzle
	// that opens later stops the next action (refuseCheck).
	puzzleWait = 500 * time.Millisecond
	// puzzlePoll is the time between two looks for it.
	puzzlePoll = 50 * time.Millisecond
	// fewWords is up to how many characters a page with a check box and without a
	// field counts as nothing but the check.
	fewWords = 600
)

// checkOfAddress tells from the address of an embedded page which check it
// belongs to.
func checkOfAddress(address string) personCheck {
	u, err := url.Parse(address)
	if err != nil {
		return personCheck{}
	}
	host, path := strings.ToLower(u.Hostname()), u.Path
	at := func(domain string) bool { return host == domain || strings.HasSuffix(host, "."+domain) }
	switch {
	case strings.Contains(path, "/recaptcha/api2/bframe"), strings.Contains(path, "/recaptcha/enterprise/bframe"):
		return personCheck{kindReCAPTCHA, checkPuzzle}
	case strings.Contains(path, "/recaptcha/api2/anchor"), strings.Contains(path, "/recaptcha/enterprise/anchor"):
		if u.Query().Get("size") == "invisible" {
			return personCheck{kindReCAPTCHA, checkHidden}
		}
		return personCheck{kindReCAPTCHA, checkInForm}
	case at("hcaptcha.com"):
		// Its pages say in the part behind # what they are.
		about, err := url.ParseQuery(u.Fragment)
		switch {
		case err != nil:
			return personCheck{}
		case about.Get("frame") == "challenge":
			return personCheck{kindHCaptcha, checkPuzzle}
		case about.Get("size") == "invisible" || about.Get("frame") == "checkbox-invisible":
			return personCheck{kindHCaptcha, checkHidden}
		case about.Get("frame") == "checkbox":
			return personCheck{kindHCaptcha, checkInForm}
		}
	case at("challenges.cloudflare.com"):
		return personCheck{kindCloudflare, checkInForm}
	case at("arkoselabs.com"), at("funcaptcha.com"):
		return personCheck{kindArkose, checkPuzzle}
	case at("captcha-delivery.com"):
		return personCheck{kindDataDome, checkWholePage}
	}
	return personCheck{}
}

// checkFacts is what findCheckJS returns.
type checkFacts struct {
	// Frames are the embedded pages, with whether they can be seen.
	Frames []struct {
		Address string `json:"address"`
		Shown   bool   `json:"shown"`
	} `json:"frames"`
	// Solved are the names of the answer fields that are filled everywhere: a
	// person did that check.
	Solved []string `json:"solved"`
	// Turnstile is Cloudflare's visible box in a page. Its embedded page is in a
	// closed component, so only the answer field beside it shows.
	Turnstile bool `json:"turnstile"`
	// Challenge is Cloudflare's own page in front of a site.
	Challenge bool `json:"challenge"`
	// GeeBox and GeePuzzle are the two visible parts of a GeeTest check.
	GeeBox    bool `json:"geeBox"`
	GeePuzzle bool `json:"geePuzzle"`
	// Fields is how many fields can be filled in, Words how long the text is.
	Fields int `json:"fields"`
	Words  int `json:"words"`
}

// answerFields are the fields into which a check puts its answer.
var answerFields = map[string]string{
	kindReCAPTCHA:  "g-recaptcha-response",
	kindHCaptcha:   "h-captcha-response",
	kindCloudflare: "cf-turnstile-response",
	kindGeeTest:    "geetest_validate",
}

// findCheckJS runs on the document of a page.
const findCheckJS = `function(answers) {` + domHelpersJS + `
  var doc = this, win = doc.defaultView;
  // Checks park what isn't needed yet far outside of the page.
  function shown(el) {
    var r = el.getBoundingClientRect();
    return seen(el) && r.width >= 20 && r.height >= 20 && r.right + win.scrollX > 0 && r.bottom + win.scrollY > 0;
  }
  function anyShown(selector) { return Array.prototype.some.call(doc.querySelectorAll(selector), shown); }
  var frames = [], fields = 0, boxes = 0, filled = {}, found = {};
  eachElement(doc, function(el) {
    var tag = el.localName, name = el.getAttribute('name');
    if (tag === 'iframe') {
      frames.push({address: el.src || '', shown: shown(el)});
      return;
    }
    if (answers.indexOf(name) >= 0) {
      found[name] = (found[name] || 0) + 1;
      if (el.value) { filled[name] = (filled[name] || 0) + 1; }
      if (name === 'cf-turnstile-response' && el.parentElement && shown(el.parentElement)) { boxes++; }
      return;
    }
    if ((tag === 'input' && !/^(hidden|submit|button|reset|image)$/.test(el.type)) || tag === 'select' ||
        tag === 'textarea' || (tag !== 'body' && el.isContentEditable)) {
      if (visible(el)) { fields++; }
    }
  });
  return {
    frames: frames,
    solved: answers.filter(function(name) { return found[name] && filled[name] === found[name]; }),
    turnstile: boxes > 0,
    challenge: typeof win._cf_chl_opt !== 'undefined',
    geeBox: anyShown('.geetest_btn,.geetest_radar_btn,.geetest_btn_click,.geetest_holder'),
    geePuzzle: anyShown('.geetest_panel_box,.geetest_popup_box,.geetest_box,.geetest_widget'),
    fields: fields,
    words: ((doc.body && doc.body.innerText) || '').trim().length
  };
}`

// strongest returns the check that stands most in the way.
func (f checkFacts) strongest() personCheck {
	var worst personCheck
	note := func(c personCheck) {
		for _, name := range f.Solved {
			if c.state != checkWholePage && name == answerFields[c.kind] {
				return
			}
		}
		if c.state > worst.state {
			worst = c
		}
	}
	for _, frame := range f.Frames {
		c := checkOfAddress(frame.Address)
		if !frame.Shown && c.state != checkNone {
			// A puzzle is on the page long before it opens.
			c.state = checkHidden
		}
		note(c)
	}
	if f.Turnstile {
		note(personCheck{kindCloudflare, checkInForm})
	}
	if f.GeeBox {
		note(personCheck{kindGeeTest, checkInForm})
	}
	if f.GeePuzzle {
		note(personCheck{kindGeeTest, checkPuzzle})
	}
	if f.Challenge {
		note(personCheck{kindCloudflare, checkWholePage})
	}
	if worst.state == checkInForm && f.Fields == 0 && f.Words <= fewWords {
		worst.state = checkWholePage
	}
	return worst
}

// findCheck looks for a check in the main page of the tab.
func findCheck(call context.Context) (personCheck, error) {
	doc, err := documentOf(call, "omnipus-check")
	if err != nil {
		return personCheck{}, err
	}
	return findCheckIn(call, doc)
}

func findCheckIn(ctx context.Context, doc runtime.RemoteObjectID) (personCheck, error) {
	names := make([]string, 0, len(answerFields))
	for _, name := range answerFields {
		names = append(names, name)
	}
	var facts checkFacts
	if err := callOn(ctx, doc, findCheckJS, &facts, names); err != nil {
		return personCheck{}, err
	}
	return facts.strongest(), nil
}

// aroundCheckJS runs on an element. It returns the addresses of the embedded
// pages of the check that the element is a part of, and the name of the check
// where it has no page of its own.
const aroundCheckJS = `function() {
  if (this.localName === 'iframe') { return {addresses: [this.src || ''], own: ''}; }
  if (this.closest('.cf-turnstile')) { return {addresses: [], own: 'cloudflare'}; }
  if (this.closest('[class^="geetest_"],[class*=" geetest_"]')) { return {addresses: [], own: 'geetest'}; }
  var box = this.closest('.g-recaptcha,.h-captcha');
  return {addresses: box ? Array.prototype.map.call(box.querySelectorAll('iframe'), function(f) { return f.src; }) : [],
    own: ''};
}`

// checkAround returns the check that an element belongs to. An action on it
// would be an attempt to solve the check.
func (el *foundElement) checkAround() (personCheck, error) {
	for f := el.page; f.parent != nil; f = f.parent {
		// The address in the element: it keeps the part behind #.
		var address string
		if err := callOn(f.parent.ctx, f.owner, `function() { return this.src || ''; }`, &address); err != nil {
			return personCheck{}, err
		}
		if c := checkOfAddress(address); c.state > checkHidden {
			return c, nil
		}
	}
	var around struct {
		Addresses []string `json:"addresses"`
		Own       string   `json:"own"`
	}
	if err := el.call(aroundCheckJS, &around); err != nil {
		return personCheck{}, err
	}
	switch around.Own {
	case "cloudflare":
		return personCheck{kindCloudflare, checkInForm}, nil
	case "geetest":
		return personCheck{kindGeeTest, checkInForm}, nil
	}
	for _, address := range around.Addresses {
		if c := checkOfAddress(address); c.state > checkHidden {
			return c, nil
		}
	}
	return personCheck{}, nil
}

// personCheckError ends an action because it met a check.
type personCheckError struct{ check personCheck }

func (e *personCheckError) Error() string {
	return "this page asks to prove that a person is there (" + e.check.kind + ")"
}

// refuseCheck stops an action on an element that belongs to a check, and every
// action while a puzzle is open or the page is nothing but a check. It has to run
// before the first input. call reaches the tab.
func refuseCheck(call context.Context, el *foundElement) error {
	c, err := el.checkAround()
	if err != nil {
		return err
	}
	if c.state == checkNone {
		if c, err = findCheck(call); err != nil {
			return err
		}
		if c.state < checkPuzzle {
			return nil
		}
	}
	return &personCheckError{c}
}

// checkAfterInput looks whether an input opened a puzzle or a page that is
// nothing but a check. It waits only on a page that has a check. When one is in
// the way it returns a personCheckError. A check box in a form comes back as
// inForm: the agent may go on with the other fields.
func checkAfterInput(call context.Context) (inForm personCheck, err error) {
	until := time.Now().Add(puzzleWait)
	for {
		c, err := findCheck(call)
		switch {
		case isPageGone(err):
			// The input opened another page, which is only just loading.
			c = personCheck{state: checkHidden}
		case err != nil:
			return personCheck{}, err
		case c.state >= checkPuzzle:
			return personCheck{}, &personCheckError{c}
		case c.state == checkNone:
			return personCheck{}, nil
		}
		if !time.Now().Before(until) {
			if c.state != checkInForm {
				c = personCheck{}
			}
			return c, nil
		}
		select {
		case <-call.Done():
			return personCheck{}, call.Err()
		case <-time.After(puzzlePoll):
		}
	}
}

// checkTimeout is how long the look for a check may take. While a dialog is open
// the page can't answer.
const checkTimeout = 2 * time.Second

// lookForCheck is checkAfterInput for a tool whose input has arrived. The only
// error is a personCheckError: that the look failed doesn't undo the input, so
// the result says it.
func lookForCheck(call context.Context, result map[string]any) error {
	limit, cancel := context.WithTimeout(call, checkTimeout)
	defer cancel()
	inForm, err := checkAfterInput(limit)
	var met *personCheckError
	switch {
	case errors.As(err, &met):
		return err
	case err != nil:
		result["person_check"] = "The page gave no answer afterwards, so it is not known whether it now asks to prove " +
			"that a person is there. Look at the page."
	}
	addCheck(result, inForm)
	return nil
}

// addCheck names a check box in the result, so that the agent leaves it to the
// person.
func addCheck(result map[string]any, c personCheck) {
	if c.state == checkInForm {
		result["person_check"] = fmt.Sprintf("This page has a check that a person is there (%s). A person has to do it. "+
			"You can fill in the other fields.", c.kind)
	}
}

// mayHandOver reports whether this agent may use browser_handover now, without a
// question to a person. When nobody can say, it may not.
func mayHandOver(ctx context.Context, reason string) bool {
	return toolPermission(ctx, "browser_handover", map[string]any{"reason": reason}) == ToolPermitted
}

// handOverCheck asks the person to answer a check in the browser. It returns
// nil for every other error.
func handOverCheck(ctx context.Context, mgr *BrowserManager, key BrowsingKey, owner TabOwner, sid,
	tool string, aud *browserAudit, err error,
) *tools.ToolResult {
	var met *personCheckError
	if !errors.As(err, &met) {
		return nil
	}
	reason := "The page asks to prove that a person is there (" + met.check.kind + ")."
	why := ""
	switch {
	case tools.ToolScheduledRun(ctx):
		why = "Nobody is there in this run"
	case !mgr.cfg.LiveViewEnabled:
		why = "The live view is off"
	case mgr.nobodyCanAct() != "":
		why = "Nobody can do it here: " + mgr.nobodyCanAct()
	case !mayHandOver(ctx, reason):
		why = "You may not ask a person to do it"
	}
	if why != "" {
		return tools.ErrorResult(fmt.Sprintf("%s: %s. %s, so I stopped.", tool, met, why))
	}
	if showErr := mgr.showChatTab(ctx, sid); showErr != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s. I stopped: %s", tool, met, showErr))
	}
	if why := mgr.imitatedInFront(sid); why != "" {
		return tools.ErrorResult(fmt.Sprintf("%s: %s. I stopped: %s", tool, met, why))
	}
	if askErr := mgr.Live().AskPerson(tools.ToolTranscriptSessionID(ctx), tools.ToolTurnID(ctx), sid, reason); askErr != nil {
		return notReached(tool, met.Error()+". ", askErr)
	}
	record := &HandoverTool{}
	record.SetAuditLogger(aud.auditLogger())
	record.recordHandover(ctx, key, owner, reason)
	asked := tools.NewToolResult(fmt.Sprintf("%s: %s. I stopped and asked the person to answer it in the browser. %s",
		tool, met, concludeAfterAsking))
	asked.Err = errHalfDone // the steps after it in one call are not run
	return asked
}

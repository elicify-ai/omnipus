package browser

// remember_device.go: Omnipus itself ticks "Remember this device" next to the second
// step of a sign-in, so that a website asks for a code less often.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/chromedp/cdproto/runtime"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// rememberPhrases are the names of the boxes that may be ticked, in small letters. The
// whole name of a box has to be one of them. A bare "remember me" is not here: it can
// mean the user name or the password.
var rememberPhrases = [][]string{
	// The device or the browser. These go first.
	slices.Concat(
		phrases("this device|this browser|this computer", "remember %|trust %|don't ask again on %|don't ask me again on %|do not ask again on %"),
		phrases("dieses gerät|diesen browser|diesen computer", "% merken|% speichern"),
		phrases("diesem gerät|diesem browser|diesem computer", "% vertrauen|auf % nicht mehr fragen|auf % nicht erneut fragen|in % nicht mehr fragen"),
		phrases("cet appareil|ce navigateur|cet ordinateur", "se souvenir de %|mémoriser %|ne plus demander sur %|ne plus me demander sur %"),
		phrases("à cet appareil|à ce navigateur|à cet ordinateur", "faire confiance %"),
		phrases("este dispositivo|este navegador|este equipo|este ordenador", "recordar %|confiar en %|no volver a preguntar en %"),
		phrases("questo dispositivo|questo browser|questo computer", "ricorda %|considera attendibile %|non chiedere più su %"),
		phrases("este dispositivo|este navegador|este computador", "lembrar %|memorizar %"),
		phrases("deste dispositivo|deste navegador|deste computador", "lembrar %"),
		phrases("neste dispositivo|neste navegador|neste computador", "confiar %|não perguntar novamente %"),
		phrases("dit apparaat|deze browser|deze computer", "% onthouden|onthoud %|% vertrouwen|vertrouw %|niet meer vragen op %"),
		phrases("to urządzenie|tę przeglądarkę|ten komputer", "zapamiętaj %"),
		phrases("temu urządzeniu|tej przeglądarce|temu komputerowi", "ufaj %|zaufaj %"),
		phrases("na tym urządzeniu|w tej przeglądarce|na tym komputerze", "nie pytaj ponownie %"),
	),
	// Staying signed in.
	{
		"stay signed in", "stay logged in", "keep me signed in", "keep me logged in",
		"angemeldet bleiben", "eingeloggt bleiben",
		"rester connecté", "rester connectée", "rester connecté(e)",
		"mantener la sesión iniciada", "mantener sesión iniciada", "permanecer conectado",
		"resta connesso", "rimani connesso", "resta collegato", "mantieni l'accesso",
		"manter sessão iniciada", "manter a sessão iniciada", "manter-me conectado", "continuar conectado",
		"aangemeld blijven", "ingelogd blijven", "blijf ingelogd", "blijf aangemeld",
		"nie wylogowuj mnie", "pozostań zalogowany",
	},
}

// phrases puts each of things in the place of % in each of sayings. Both are lists with |.
func phrases(things, sayings string) []string {
	ways, names := strings.Split(sayings, "|"), strings.Split(things, "|")
	all := make([]string, 0, len(ways)*len(names))
	for _, saying := range ways {
		for _, thing := range names {
			all = append(all, strings.Replace(saying, "%", thing, 1))
		}
	}
	return all
}

// timeUnits are the words that make a number a time, in the languages of the phrases.
const timeUnits = `minutes?|hours?|days?|weeks?|months?|years?` +
	`|minuten?|stunden?|tag|tagen?|wochen?|monat|monaten?|jahr|jahren?` +
	`|heures?|jours?|semaines?|mois|ans?|années?` +
	`|minutos?|horas?|días?|semanas?|mes|meses|años?` +
	`|minut[oi]|or[ae]|giorn[oi]|settiman[ae]|mes[ei]|ann[oi]` +
	`|dias?|mês|anos?` +
	`|minuut|uur|uren|dag|dagen|week|weken|maand|maanden|jaar|jaren` +
	`|minut|minut[aęy]|godzin|godzin[aęy]|dzień|dni|tydzień|tygodni|tygodnie|miesiąc|miesiące|miesięcy|rok|lata?`

const (
	notTickedNote     = "Omnipus could not tick %q, so the website may ask for a code again next time."
	tickNotLookedNote = "Omnipus could not check whether the page offers to remember this device."

	// tickHoldTime is how long after the click Omnipus looks whether the box is ticked:
	// a page can tick it a moment later, or take the tick back.
	tickHoldTime = 500 * time.Millisecond
)

// rememberBoxJS runs on the field for a code with so many chars, or on a document. It
// ticks the box that fits and returns its name with a function that says whether it still
// is ticked, or null when there is none or it isn't clear which one is meant. A page can
// hide a box and show only its label.
const rememberBoxJS = `function(kinds, chars) {` + domHelpersJS + boxRunJS + `
  var field = this.nodeType === Node.DOCUMENT_NODE ? null : this, page = field ? field.ownerDocument : this;
  if (field && !field.isConnected) { return null; }
  // The code goes into a run of boxes only if there is one for each character.
  var run = field && field.localName === 'input' && chars > 1 ? boxRun(field) : [];
  var code = new Set(run.length === chars ? run : [field]), password = false;
  function formOf(el) { return el.form || el.closest('form'); }
  var form = field && formOf(field);
  function isOn(el) { return el.localName === 'input' ? el.checked : el.getAttribute('aria-checked') === 'true'; }
  function wordsOf(els) { return els.map(function(el) { return el.innerText; }).join(' '); }
  function oneLine(text) { return text.replace(/\s+/g, ' ').trim(); }
  // A time such as "for 30 days" may stand anywhere in the name.
  function plain(name) {
    return name.normalize('NFC').toLowerCase().replace(/[\u2018\u2019]/g, "'").replace(/ ?[.!:]$/, '')
      .replace(/(?:^| )\(?(?:(?:for|für|pendant|pour|durante|por|per|voor|gedurende|przez|na) )?\d{1,3} (?:` + timeUnits + `)\)?(?= |$)/u, '').trim();
  }
  function look(everywhere) {
    var boxes = [];
    eachElement(page, function(el) {
      var own = el.localName === 'input';
      if (own && el.type === 'password' && !code.has(el) && visible(el)) { password = true; }
      if (own ? el.type !== 'checkbox' : !/^(checkbox|switch)$/.test(el.getAttribute('role') || '')) { return; }
      if (field && !everywhere && formOf(el) !== form) { return; }
      var labels = Array.prototype.slice.call(el.labels || []), root = el.getRootNode();
      var named = (el.getAttribute('aria-labelledby') || '').split(/\s+/)
        .map(function(id) { return id && root.getElementById(id); }).filter(Boolean);
      // A box that is switched off can't be ticked. It counts only if it is ticked already.
      if ((el.matches(':disabled') || el.getAttribute('aria-disabled') === 'true') && !isOn(el)) { return; }
      if (!seen(el) && !labels.some(seen)) { return; }
      var name = oneLine(wordsOf(named) || el.getAttribute('aria-label') || wordsOf(labels) || (own ? '' : el.innerText) || el.title || '');
      boxes.push({el: el, name: name, plain: plain(name)});
    });
    return boxes;
  }
  var boxes = look();
  if (password) { return null; }
  for (var i = 0; i < kinds.length; i++) {
    var fit = boxes.filter(function(box) { return kinds[i].indexOf(box.plain) >= 0; });
    if (fit.length === 0) { continue; }
    if (fit.length > 1 || isOn(fit[0].el)) { return null; }
    var box = fit[0], old = new Set();
    eachElement(page, function(el) { old.add(el); });
    box.el.click();
    return {name: box.name, held: function() {
      if (box.el.isConnected) { return isOn(box.el); }
      // The page has built it anew. It is only certain which one that is if there is a single
      // box with this name, made after the click: in the same form, or in a new one if that
      // form is gone too.
      var rebuilt = form && !form.isConnected;
      var same = look(rebuilt).filter(function(other) { return other.name === box.name; });
      if (same.length !== 1 || old.has(same[0].el)) { return false; }
      if (rebuilt && (!formOf(same[0].el) || old.has(formOf(same[0].el)))) { return false; }
      return isOn(same[0].el);
    }};
  }
  return null;
}`

// rememberTick is what came of the box: its name when it is ticked, or a note. box is the
// handle on it, "" without a tick.
type rememberTick struct {
	name, note string
	box        runtime.RemoteObjectID
}

// boxHeldJS runs on the handle of a box.
const boxHeldJS = `function() { return {name: this.name, held: this.held()}; }`

type boxHeld struct {
	Name string `json:"name"`
	Held bool   `json:"held"`
}

// still is what is left of the tick after a code that didn't go in whole. Only a box that is
// ticked now is named: if the page has removed it, the next try ticks the new one. If
// nobody can look, the note says so.
func (r rememberTick) still(ctx context.Context) rememberTick {
	if r.box == "" {
		return r
	}
	var now boxHeld
	switch err := callOn(ctx, r.box, boxHeldJS, &now); {
	case err == nil && now.Held:
		return r
	case err == nil || isPageGone(err):
		return rememberTick{}
	default:
		logger.WarnCF("browser", "Could not look at the box that remembers this device", map[string]any{"error": err.Error()})
		return rememberTick{note: tickNotLookedNote}
	}
}

// tell adds it to the result of a call that ended without addTo: the box stays ticked,
// whatever came after it.
func (r rememberTick) tell(result *tools.ToolResult) *tools.ToolResult {
	var notes []resultNote
	if r.name != "" {
		notes = append(notes, resultNote{"ticked", r.name})
	}
	if r.note != "" {
		notes = append(notes, resultNote{"note", r.note})
	}
	if len(notes) == 0 {
		return result
	}
	told := *result
	told.ForLLM = withNotes(llmText(result), notes)
	return &told
}

// addTo puts it into a result.
func (r rememberTick) addTo(result map[string]any) {
	if r.name != "" {
		result["ticked"] = r.name
	}
	if r.note == "" {
		return
	}
	if before, _ := result["note"].(string); before != "" {
		result["note"] = before + " " + r.note
		return
	}
	result["note"] = r.note
}

// tickRemember ticks the box that offers to remember the device. from is the field for a
// code with so many chars, or the document of a page, and ctx reaches it. A page change
// that the tick begins is over when it returns. An error means that the page is gone, that
// it opened a dialog, or that the time of the call is over; the box may be ticked even then,
// and the note says that nobody could look.
func tickRemember(
	ctx context.Context, c tabCall, dialog dialogWatch, from runtime.RemoteObjectID, chars int,
) (rememberTick, error) {
	ends := func(err error) bool { return isPageGone(err) || dialog.opened() != nil || c.call.Err() != nil }
	notLooked := func(err error) rememberTick {
		logger.WarnCF("browser", "Could not look for a box that remembers this device", map[string]any{"error": err.Error()})
		return rememberTick{note: tickNotLookedNote}
	}
	box, err := callForObject(ctx, from, rememberBoxJS, rememberPhrases, chars)
	if errors.Is(err, ErrEmptyAXTree) {
		return rememberTick{}, nil // null: there is no box to tick
	}
	if err != nil {
		if ends(err) {
			return rememberTick{note: tickNotLookedNote}, err
		}
		return notLooked(err), nil
	}
	hold := time.NewTimer(tickHoldTime)
	defer hold.Stop()
	dialog.settle(c)
	select {
	case <-ctx.Done():
		return rememberTick{note: tickNotLookedNote}, ctx.Err()
	case <-hold.C:
	}
	var now boxHeld
	if err := callOn(ctx, box, boxHeldJS, &now); err != nil {
		if ends(err) {
			return rememberTick{note: tickNotLookedNote}, err
		}
		return notLooked(err), nil
	}
	if !now.Held {
		return rememberTick{note: fmt.Sprintf(notTickedNote, now.Name)}, nil
	}
	return rememberTick{name: now.Name, box: box}, nil
}

// tickRemember does it on the page that waits for an approval, before the person is
// asked. refused is the result when the page opened a dialog because of it.
func (a *approval) tickRemember() (refused *tools.ToolResult) {
	mgr, key, owner := a.scope.mgr, a.scope.key, a.scope.owner
	if personTookWheel(a.turn, mgr, key, owner) {
		return nil // the card notices it
	}
	busy, release := leaseWrite(a.turn, mgr, key, owner, tools.ToolAgentID(a.turn), a.tool)
	if busy != nil {
		a.ticked.note = tickNotLookedNote
		return nil
	}
	defer release()
	c, done := startTabCall(mgr, a.turn, a.tab, signInLookTimeout)
	defer done()
	dialog, stop := watchForDialog(c)
	defer stop()
	c.call = dialog.until(c.call)
	_, main, closePages, err := openPage(c, a.tool, frameTop)
	if err == nil {
		defer closePages()
		a.ticked, err = tickRemember(dialog.until(main.ctx), c, dialog, main.doc, 0)
	}
	switch opened := dialog.opened(); {
	case opened != nil:
		return a.ticked.tell(tools.ErrorResult(dialogBlockedError(a.tool, opened).Error()))
	case err != nil:
		a.ticked = rememberTick{note: tickNotLookedNote}
	}
	return nil
}

package browser

// keys.go: the keys that browser_press_key sends, alone or with held keys, and
// how they reach the page.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// namedKeys are the keys with a name. A letter, a digit and a sign stand for
// themselves.
var namedKeys = map[string]string{
	"Enter":      kb.Enter,
	"Tab":        kb.Tab,
	"Escape":     kb.Escape,
	"Backspace":  kb.Backspace,
	"Delete":     kb.Delete,
	"Insert":     kb.Insert,
	"Space":      " ",
	"ArrowUp":    kb.ArrowUp,
	"ArrowDown":  kb.ArrowDown,
	"ArrowLeft":  kb.ArrowLeft,
	"ArrowRight": kb.ArrowRight,
	"Home":       kb.Home,
	"End":        kb.End,
	"PageUp":     kb.PageUp,
	"PageDown":   kb.PageDown,
	"F1":         kb.F1,
	"F2":         kb.F2,
	"F3":         kb.F3,
	"F4":         kb.F4,
	"F5":         kb.F5,
	"F6":         kb.F6,
	"F7":         kb.F7,
	"F8":         kb.F8,
	"F9":         kb.F9,
	"F10":        kb.F10,
	"F11":        kb.F11,
	"F12":        kb.F12,
}

// mainModifier is the key that people hold for shortcuts on this computer: Cmd
// on macOS, Ctrl elsewhere. The browser runs on the same computer.
var mainModifier = mainModifierOn(runtime.GOOS)

func mainModifierOn(system string) chromedp.Modifier {
	if system == "darwin" {
		return chromedp.ModifierMeta
	}
	return chromedp.ModifierCtrl
}

// namedModifiers are the keys that can be held. An agent doesn't know the
// computer, so Ctrl and Cmd both mean the main shortcut key: Ctrl+A selects all
// everywhere. Control and Meta mean exactly that key.
var namedModifiers = map[string]chromedp.Modifier{
	"Ctrl":    mainModifier,
	"Cmd":     mainModifier,
	"Command": mainModifier,
	"Control": chromedp.ModifierCtrl,
	"Meta":    chromedp.ModifierMeta,
	"Alt":     chromedp.ModifierAlt,
	"Option":  chromedp.ModifierAlt,
	"Shift":   chromedp.ModifierShift,
}

// acceptedKeyNames lists the named keys, always in the same order.
func acceptedKeyNames() string {
	return strings.Join(slices.Sorted(maps.Keys(namedKeys)), ", ")
}

// parseKeySpec reads a key or a combination, such as "Enter", "?" or
// "Ctrl+Shift+K". key is one character of the key table of the library.
func parseKeySpec(spec string) (key string, mods []chromedp.Modifier, err error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return "", nil, errors.New("'key' parameter is required")
	}
	var held []string
	name := spec
	switch {
	case spec == "+":
	case strings.HasSuffix(spec, "++"): // the plus key itself, with held keys
		held, name = strings.Split(strings.TrimSuffix(spec, "++"), "+"), "+"
	default:
		parts := strings.Split(spec, "+")
		held, name = parts[:len(parts)-1], strings.TrimSpace(parts[len(parts)-1])
	}
	for _, h := range held {
		h = strings.TrimSpace(h)
		m, ok := namedModifiers[h]
		if !ok {
			return "", nil, unknownKeyErr(h, slices.Sorted(maps.Keys(namedModifiers)))
		}
		if !slices.Contains(mods, m) {
			mods = append(mods, m)
		}
	}

	if key, ok := namedKeys[name]; ok {
		return key, mods, nil
	}
	sign := []rune(name)
	if len(sign) != 1 || !unicode.IsPrint(sign[0]) {
		return "", nil, unknownKeyErr(name, slices.Sorted(maps.Keys(namedKeys)))
	}
	switch {
	case slices.Contains(mods, chromedp.ModifierShift):
		return string(withShift(sign[0])), mods, nil
	case len(mods) > 0:
		// Ctrl+K names the key K. It doesn't ask for Shift.
		return string(unicode.ToLower(sign[0])), mods, nil
	default:
		return name, nil, nil
	}
}

// withShift returns what the key of a sign gives while Shift is held.
func withShift(r rune) rune {
	key, ok := kb.Keys[r]
	if !ok {
		return unicode.ToUpper(r)
	}
	if key.Shift {
		return r
	}
	for _, other := range slices.Sorted(maps.Keys(kb.Keys)) {
		if k := kb.Keys[other]; k.Shift && k.Print && k.Code == key.Code {
			return other
		}
	}
	return r
}

// otherKeyNames lists aliases that do not match the supported key spellings.
var otherKeyNames = map[string]string{
	"return": "Enter", "pgup": "PageUp", "pgdn": "PageDown", "win": "Meta", "windows": "Meta", "super": "Meta",
}

// maxKeyHints is how many close matches the refusal of an unknown key names.
const maxKeyHints = 3

// unknownKeyErr refuses a key and names the closest ones. names must be sorted.
func unknownKeyErr(given string, names []string) error {
	low := strings.ToLower(given)
	distance := func(name string) int {
		if otherKeyNames[low] == name {
			return 0
		}
		if n := strings.ToLower(name); len(low) > 1 && (strings.Contains(n, low) || strings.HasPrefix(low, n)) {
			return 0
		}
		return editDistance(low, strings.ToLower(name))
	}
	nearby := slices.Clone(names)
	slices.SortStableFunc(nearby, func(a, b string) int { return distance(a) - distance(b) })
	limit := distance(nearby[0]) + 1
	nearby = nearby[:min(len(nearby), maxKeyHints)]
	hints := slices.DeleteFunc(nearby, func(name string) bool { return distance(name) > limit })
	return fmt.Errorf("the key %q is unknown. Did you mean %s?", given, strings.Join(hints, ", "))
}

// editDistance is how many letters must be added, removed or changed to turn
// one word into the other.
func editDistance(a, b string) int {
	from, to := []rune(a), []rune(b)
	row := make([]int, len(to)+1)
	for j := range row {
		row[j] = j
	}
	for i, r := range from {
		corner := row[0]
		row[0] = i + 1
		for j, s := range to {
			change := corner
			if r != s {
				change++
			}
			corner = row[j+1]
			row[j+1] = min(change, row[j]+1, row[j+1]+1)
		}
	}
	return row[len(to)]
}

// browserShortcutNote says which tool does the job of a shortcut that belongs to
// the browser itself. The key reaches only the page. It returns "" for every
// other key.
func browserShortcutNote(key string, mods []chromedp.Modifier) string {
	held := func(want ...chromedp.Modifier) bool {
		return len(mods) == len(want) && !slices.ContainsFunc(want, func(m chromedp.Modifier) bool {
			return !slices.Contains(mods, m)
		})
	}
	job := ""
	switch {
	case held(mainModifier):
		job = map[string]string{
			"t": "browser_open_tab opens a tab",
			"n": "browser_open_tab opens a tab",
			"w": "browser_close_tab closes a tab",
			"l": "browser_navigate opens an address",
			"r": "browser_navigate with the same url loads the page again",
			"f": "browser_get_text with find searches the page",
			"p": `browser_screenshot with format "pdf" saves the page as PDF`,
		}[key]
	case len(mods) == 0 && key == kb.F5:
		job = "browser_navigate with the same url loads the page again"
	case len(mods) == 0 && key == kb.F12:
		job = `browser_get_text with source "messages" or "network" reads what the developer tools show`
	}
	if key == kb.Tab && held(chromedp.ModifierCtrl) {
		job = "browser_switch_tab goes to another tab"
	}
	if job == "" {
		return ""
	}
	return "Only the page got this key, not the browser around it. " + job + "."
}

// editingCommand returns the editing command that macOS puts behind a key. On
// other systems the browser knows these shortcuts itself.
func editingCommand(ev input.DispatchKeyEventParams) string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	// Redo is Cmd+Shift+Z there, but an agent may as well use Ctrl+Y.
	if ev.Modifiers == int64(chromedp.ModifierMeta) && strings.EqualFold(ev.Key, "y") {
		return "redo"
	}
	return macEditingCommand(ev)
}

// keyEvents are what a page sees first of a key.
var keyEvents = []string{"keydown"}

// stroke presses a key once, with the held keys around it. The page of the
// pointer gets it. The held keys go down before deliver watches for the key, so
// they can't be taken for it.
func (p *pointer) stroke(ctx context.Context, key string, mods []chromedp.Modifier, deliver delivery) (err error) {
	defer func() { err = errors.Join(err, p.letGo(ctx)) }()
	if err := p.hold(ctx, mods); err != nil {
		return err
	}
	return deliver(keyEvents, func() error { return p.keyEventsOf(ctx, key) })
}

// keyEventsOf sends the events of one key.
func (p *pointer) keyEventsOf(ctx context.Context, key string) error {
	if err := p.mayGoOn(ctx); err != nil {
		return err
	}
	r := []rune(key)[0]
	// Ctrl, Alt and Meta make a shortcut of a key, so it must not type its sign
	// as well. Enter keeps its event: pages listen for it with Ctrl, too.
	shortcut := p.mods&^int64(chromedp.ModifierShift) != 0 && key != kb.Enter
	p.pressed++
	events := kb.Encode(r)
	for i, ev := range events {
		ev.Modifiers |= p.mods
		switch ev.Type {
		case kb.KeyDown:
			if name := editingCommand(*ev); name != "" {
				ev.Commands = []string{name}
			}
			up := *ev
			up.Type, up.Commands = kb.KeyUp, nil
			p.key = &up
			if next := *events[i+1]; next.Type == kb.KeyChar && !shortcut {
				next.Modifiers |= p.mods
				p.sign = &next
			}
		case kb.KeyChar:
			if shortcut {
				continue
			}
			// Chrome's answer to the key took time. A person may be in another field now.
			if err := goOn(ctx, p.taken); err != nil {
				return err
			}
			p.sign = nil
		case kb.KeyUp:
			p.key = nil
		}
		if err := newTabCommand(input.DispatchKeyEvent, *ev).Do(ctx, p.page); err != nil {
			return err
		}
	}
	return nil
}

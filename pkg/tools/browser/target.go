package browser

// target.go — how an agent names an element: the Locator, its arguments and the
// checks that need no page. lookup.go finds the element.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/chromedp/cdproto/accessibility"
)

// Locator is the closed set of ways an agent may name an element.
//
// EXACTLY ONE locator KIND may be populated: CSS/text, or role+name. Supplying
// both kinds is an ErrLocatorConflict that NAMES both populated fields — never
// a silent precedence rule ("honoured in that documented order" is a weaker
// contract than "exactly one", and an agent cannot tell which of its two
// locators actually ran).
//
// Selector and Text together are ONE kind, not two. That composite — "match
// this visible text, but only among elements inside this CSS scope" — is what
// the tools promise, so the conflict rule is drawn between the CSS/text kind and
// the role+name kind. See TestLocator_ConflictNamesBothFields.
type Locator struct {
	// Selector is a CSS selector, optionally with a trailing
	// :has-text()/:text-is()/:text() pseudo.
	Selector string
	// Text is a visible-text substring. NOT valid on browser_type, whose own
	// `text` argument is the VALUE it types, not a way to name an element.
	Text string
	// Role is an ARIA/computed role, e.g. "button", "combobox", "link".
	Role string
	// Name is the computed accessible name, e.g. "Submit".
	Name string
	// Index is a 0-based disambiguator used when the locator matches more
	// than one element; nil means "the match must be unique".
	//
	// A pointer, not an (int, bool) pair: the two-field form permits an
	// Index:3 / HasIndex:false state that nothing validates and that reads
	// as a deliberate choice in a debugger.
	Index *int
	// Frame limits the search to one embedded page or, with "top", to the main
	// page.
	Frame string
}

// String names the element in a message: `"button.del"`, `text "Pay"` or
// `role=button name="Pay"`.
func (l Locator) String() string {
	switch {
	case l.Text != "" && l.Selector != "":
		return fmt.Sprintf("text %q in %q", l.Text, l.Selector)
	case l.Text != "":
		return fmt.Sprintf("text %q", l.Text)
	case l.Selector != "":
		return strconv.Quote(l.Selector)
	default:
		return displayRoleName(l)
	}
}

// locatorKind is the closed set of resolution branches. It is unexported and
// derived, never supplied by a caller.
type locatorKind int

const (
	locatorKindNone locatorKind = iota
	// locatorKindCSS covers Selector, Text, and the composite Selector+Text.
	locatorKindCSS
	locatorKindRoleName
)

// kind reports which locator kind this Locator populates, and the field names
// that populated it (for error messages).
func (l Locator) kind() (locatorKind, []string) {
	var css, role []string
	if l.Selector != "" {
		css = append(css, "selector")
	}
	if l.Text != "" {
		css = append(css, "text")
	}
	if l.Role != "" {
		role = append(role, "role")
	}
	if l.Name != "" {
		role = append(role, "name")
	}
	switch {
	case len(css) > 0 && len(role) > 0:
		return locatorKindNone, append(css, role...)
	case len(role) > 0:
		return locatorKindRoleName, role
	case len(css) > 0:
		return locatorKindCSS, css
	default:
		return locatorKindNone, nil
	}
}

// ErrLocatorConflict is returned when more than one locator KIND is populated,
// or when a tool is handed a locator kind it does not accept. It names the
// offending fields and the tool; it NEVER picks a winner.
//
// It keeps the Err prefix for the same reason ErrNotActionable does: the name
// is fixed by the shared D2 interface contract the other browser streams code
// against. Keep the suppression below to ONE line — gofmt moves a //nolint
// directive to the end of its comment block, so a multi-line rationale ends up
// severed from its own first clause.
//
//nolint:errname // Name fixed by the shared D2 interface contract; see above.
type ErrLocatorConflict struct {
	// Fields are the populated locator argument names, agent-facing (the
	// JSON parameter names, not the Go field names).
	Fields []string
	// Tool is the tool that received them, e.g. "browser_click".
	Tool string
	// Reason, when non-empty, explains why this combination is not accepted
	// by this particular tool.
	Reason string
}

func (e *ErrLocatorConflict) Error() string {
	fields := strings.Join(e.Fields, " and ")
	if e.Reason != "" {
		return fmt.Sprintf("%s: %s cannot be used together here: %s. Supply exactly one way to name the element.",
			e.Tool, fields, e.Reason)
	}
	return fmt.Sprintf("%s: %s name the element in two different ways; supply exactly one of {selector/text, role+name}.",
		e.Tool, fields)
}

// ErrEmptyAXTree is returned when the role+name branch cannot query an
// accessibility tree at all — a tab that has not committed a document. Named
// so an agent can tell it apart from "the element is not there yet"; a
// nil-deref or a silent zero-match would read as the latter.
var ErrEmptyAXTree = errors.New("the page has no committed document, so it has no accessibility tree to search")

// validateLocator checks everything about a locator that needs no page.
func validateLocator(toolName string, loc Locator) (locatorKind, error) {
	kind, fields := loc.kind()
	if kind == locatorKindNone {
		if len(fields) > 0 {
			return locatorKindNone, &ErrLocatorConflict{Fields: fields, Tool: toolName}
		}
		return locatorKindNone, fmt.Errorf("%s: no locator given; supply `selector`, `text`, or `role`+`name`", toolName)
	}
	if loc.Index != nil && *loc.Index < 0 {
		return locatorKindNone, fmt.Errorf("%s: `index` must be 0 or greater, got %d", toolName, *loc.Index)
	}
	return kind, nil
}

// axValueString flattens an accessibility.Value's string payload, tolerating
// the nil and non-string cases CDP allows.
func axValueString(v *accessibility.Value) string {
	if v == nil || len(v.Value) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(v.Value, &s); err == nil {
		return s
	}
	return strings.Trim(string(v.Value), `"`)
}

// displayRoleName renders a role+name locator the way an agent wrote it, for
// error messages: role=button name="Submit".
func displayRoleName(loc Locator) string {
	var parts []string
	if loc.Role != "" {
		parts = append(parts, "role="+loc.Role)
	}
	if loc.Name != "" {
		parts = append(parts, fmt.Sprintf("name=%q", loc.Name))
	}
	if loc.Index != nil {
		parts = append(parts, fmt.Sprintf("index=%d", *loc.Index))
	}
	return strings.Join(parts, " ")
}

// ---------------------------------------------------------------------------
// Argument parsing
// ---------------------------------------------------------------------------

// withRoleNameParams adds the arguments that every tool with a locator takes in
// the same way.
func withRoleNameParams(into map[string]any) map[string]any {
	into["role"] = map[string]any{"type": "string", "description": "ARIA role, e.g. button, link."}
	into["name"] = map[string]any{"type": "string", "description": "Accessible name for role."}
	into["index"] = map[string]any{"type": "integer", "description": "Pick one when several match (0-based)."}
	into["frame"] = map[string]any{
		"type":        "string",
		"description": "Part of an embedded page's title, name or url; \"top\" = main page.",
	}
	return into
}

// parseLocatorArgs reads the locator from a tool's arguments. textIsLocator is
// false for browser_type, whose text is what it types.
func parseLocatorArgs(toolName string, args map[string]any, textIsLocator bool) (Locator, error) {
	loc := Locator{}
	loc.Selector, _ = args["selector"].(string)
	loc.Role, _ = args["role"].(string)
	loc.Name, _ = args["name"].(string)
	loc.Frame, _ = args["frame"].(string)
	text, _ := args["text"].(string)
	if textIsLocator {
		loc.Text = text
	} else if text != "" && loc.empty() {
		return Locator{}, fmt.Errorf("%s: text is what gets typed. Name the field with selector, or role with name. "+
			"Nothing was typed.", toolName)
	}

	if raw, ok := args["index"]; ok && raw != nil {
		f, ok := raw.(float64)
		if !ok {
			i, iok := raw.(int)
			if !iok {
				return Locator{}, fmt.Errorf("%s: `index` must be a whole number", toolName)
			}
			f = float64(i)
		}
		if f != math.Trunc(f) {
			return Locator{}, fmt.Errorf("%s: `index` must be a whole number, got %v", toolName, f)
		}
		i := int(f)
		loc.Index = &i
	}
	return loc, nil
}

// empty reports whether nothing at all was supplied to find an element by.
func (l Locator) empty() bool {
	return l.Selector == "" && l.Text == "" && l.Role == "" && l.Name == ""
}

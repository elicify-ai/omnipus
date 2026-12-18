package skills

// Catalog failures of a skill download (#2051 round 4, Chief Architect ruling
// of 6 Dec 2026 08:58Z): a name that several publishers use, a catalog that
// answered with an error or could not be reached, a package over the download
// limit and a checksum mismatch are told apart from a local staging failure,
// so the REST layer never answers a catalog problem with disk advice.

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"unicode"

	"github.com/elicify-ai/omnipus/pkg/utils"
)

var (
	// ErrAmbiguousSlug: the catalog publishes this slug under several
	// publishers and the request named none.
	ErrAmbiguousSlug = errors.New("ambiguous skill slug")
	// ErrCatalogFailed: the catalog could not be reached, answered with an
	// error, or sent a package over the download limit.
	ErrCatalogFailed = errors.New("skill catalog failure")
	// ErrCatalogChecksum: the downloaded package does not match the
	// catalog's checksum.
	ErrCatalogChecksum = errors.New("skill catalog checksum mismatch")
)

// maxCatalogMessageRunes bounds the catalog's own message quoted to a person.
const maxCatalogMessageRunes = 300

// CatalogError is a download failure on the catalog's side. Kind is one of
// ErrAmbiguousSlug, ErrCatalogFailed or ErrCatalogChecksum. Its text is the
// underlying error's text, unchanged, so callers that only print it (the
// install_skill tool) read exactly what they read before.
type CatalogError struct {
	Kind error
	// Answered is true when the catalog sent an HTTP answer (Message is
	// then its own words, when it gave any); false when it was not reached.
	Answered bool
	// TooLarge is true when the package exceeded the download limit.
	TooLarge bool
	// Message is the catalog's own message (bounded, one line), or, when
	// the catalog was not reached, the connection failure's reason.
	Message string
	cause   error
}

func (e *CatalogError) Error() string { return e.cause.Error() }

func (e *CatalogError) Unwrap() []error { return []error{e.Kind, e.cause} }

// classifyDownloadError turns a download failure into a *CatalogError when
// the catalog side is at fault, and returns any other (local) error as is.
func classifyDownloadError(err error) error {
	if err == nil {
		return nil
	}
	var status *utils.HTTPStatusError
	if errors.As(err, &status) {
		kind := ErrCatalogFailed
		if status.StatusCode == 409 && isAmbiguousSlugBody(status.Body) {
			kind = ErrAmbiguousSlug
		}
		return &CatalogError{Kind: kind, Answered: true, Message: catalogMessage(status.Body), cause: err}
	}
	if errors.Is(err, utils.ErrDownloadTooLarge) {
		return &CatalogError{Kind: ErrCatalogFailed, Answered: true, TooLarge: true, cause: err}
	}
	var netErr *url.Error
	if errors.As(err, &netErr) {
		return &CatalogError{Kind: ErrCatalogFailed, Message: oneLine(netErr.Err.Error()), cause: err}
	}
	return err
}

// isAmbiguousSlugBody reports whether a 409 answer is ClawHub's
// ambiguous-slug refusal: the JSON code AMBIGUOUS_SKILL_SLUG, or the plain
// "Ambiguous skill slug" text the download endpoint sends.
func isAmbiguousSlugBody(body string) bool {
	return strings.Contains(body, "AMBIGUOUS_SKILL_SLUG") ||
		strings.Contains(strings.ToLower(body), "ambiguous skill slug")
}

// catalogMessage extracts the catalog's own message from an answer body: the
// "message" or "error" string of a JSON object, else the body text. The
// result is one line of at most maxCatalogMessageRunes runes ("…" marks a cut).
func catalogMessage(body string) string {
	var obj map[string]any
	if json.Unmarshal([]byte(body), &obj) == nil {
		for _, key := range []string{"message", "error"} {
			if s, ok := obj[key].(string); ok && strings.TrimSpace(s) != "" {
				return oneLine(s)
			}
		}
		return ""
	}
	return oneLine(body)
}

// oneLine collapses whitespace and control characters and bounds the text.
func oneLine(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " ")
	if r := []rune(s); len(r) > maxCatalogMessageRunes {
		s = string(r[:maxCatalogMessageRunes]) + "…"
	}
	return s
}

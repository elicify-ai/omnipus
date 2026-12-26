package browsersession

import "strings"

// uaReadLimit is how much of the User-Agent header is read (Dataset D-16).
const uaReadLimit = 512

// LabelFromUserAgent derives the row label and device kind from the first
// 512 bytes of a User-Agent header with the fixed rules of Dataset D-16; no
// parsing library (Ambiguity Warning 1). The header is never stored or
// logged.
func LabelFromUserAgent(ua string) (label, deviceKind string) {
	if len(ua) > uaReadLimit {
		ua = ua[:uaReadLimit]
	}
	has := func(tok string) bool { return strings.Contains(ua, tok) }

	browser := ""
	switch {
	case has("Edg/"):
		browser = "Edge"
	case has("OPR/"):
		browser = "Opera"
	case has("Firefox/") || has("FxiOS/"):
		browser = "Firefox"
	case has("Chrome/") || has("CriOS/"):
		browser = "Chrome"
	case has("Safari/") && has("Version/"):
		browser = "Safari"
	}

	system := ""
	switch {
	case has("iPad"):
		system = "iPadOS"
	case has("iPhone"):
		system = "iOS"
	case has("Android"):
		system = "Android"
	case has("CrOS"):
		system = "ChromeOS"
	case has("Windows NT"):
		system = "Windows"
	case has("Macintosh"):
		system = "macOS"
	case has("Linux"):
		system = "Linux"
	}

	switch {
	case has("iPad") || (has("Android") && !has("Mobile")):
		deviceKind = "tablet"
	case has("iPhone") || (has("Android") && has("Mobile")):
		deviceKind = "phone"
	case system == "Windows" || system == "macOS" || system == "Linux" || system == "ChromeOS":
		deviceKind = "desktop"
	default:
		deviceKind = "unknown"
	}

	switch {
	case browser == "":
		label = "Unknown browser"
	case system == "":
		label = browser
	default:
		label = browser + " on " + system
	}
	return label, deviceKind
}

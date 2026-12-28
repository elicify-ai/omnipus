package cdppipe

import (
	"cmp"
	"runtime"
	"strings"
)

// withUTF8FileNames returns env, on Linux with what utf8FileNames adds.
func withUTF8FileNames(env []string) []string {
	if runtime.GOOS != "linux" {
		return env
	}
	return append(env, utf8FileNames(env)...)
}

// utf8FileNames returns what to add to the environment of Chrome on Linux so
// that it can use every file name. It is nil when env already names UTF-8.
//
// Chrome up to version 159 turns the bytes of a name into letters with the C
// library, which reads LC_ALL, LC_CTYPE and LANG in this order. A container often
// sets none of them: then an upload loses each file with a letter outside ASCII,
// and a download its name, both without an error. Chrome 160 no longer needs this;
// once no older one is in use, this file can go.
//
// LC_CTYPE alone leaves the language that Chrome tells websites as it is. LC_ALL
// would win over it, so its value moves to LC_MESSAGES, which is where the
// language comes from.
func utf8FileNames(env []string) []string {
	var all, ctype, lang string
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		value := strings.TrimPrefix(entry[len(name):], "=")
		switch name {
		case "LC_ALL":
			all = value
		case "LC_CTYPE":
			ctype = value
		case "LANG":
			lang = value
		}
	}
	locale := strings.ToLower(cmp.Or(all, ctype, lang))
	switch {
	case strings.Contains(locale, "utf-8"), strings.Contains(locale, "utf8"):
		return nil
	case all == "":
		return []string{"LC_CTYPE=C.UTF-8"}
	default:
		return []string{"LC_ALL=", "LC_MESSAGES=" + all, "LC_CTYPE=C.UTF-8"}
	}
}

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package credentials

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
)

// ErrNotAWebsite refuses an address that does not name a website.
var ErrNotAWebsite = errors.New("not the address of a website: give scheme and host, for example https://shop.example")

// WebsiteOf returns the website an address belongs to: scheme, host and, if
// it is not the usual one, port, written the way a browser writes a page's
// origin. Path, query and fragment do not matter. An address with a user name
// in it is refused.
func WebsiteOf(address string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.User != nil || u.Opaque != "" {
		return "", ErrNotAWebsite
	}
	scheme := strings.ToLower(u.Scheme)
	usualPort := map[string]string{"http": "80", "https": "443"}[scheme]
	if usualPort == "" {
		return "", ErrNotAWebsite
	}
	host, err := browserHost(u.Hostname())
	if err != nil {
		return "", err
	}
	site := scheme + "://" + host
	if port := u.Port(); port != "" {
		number, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return "", ErrNotAWebsite
		}
		if port = strconv.FormatUint(number, 10); port != usualPort {
			site += ":" + port
		}
	}
	return site, nil
}

// browserHost writes a host name as a browser does: lower case, letters
// outside ASCII as punycode, IPv6 in brackets in its short form.
func browserHost(host string) (string, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" {
			return "", ErrNotAWebsite
		}
		if addr.Is6() {
			return "[" + addr.String() + "]", nil
		}
		return addr.String(), nil
	}
	host = strings.ToLower(host)
	if strings.IndexFunc(host, func(r rune) bool { return r > unicode.MaxASCII }) >= 0 {
		ascii, err := idna.Lookup.ToASCII(host)
		if err != nil {
			return "", ErrNotAWebsite
		}
		host = ascii
	}
	if host == "" || strings.ContainsFunc(host, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '.' && r != '-' && r != '_'
	}) {
		return "", ErrNotAWebsite
	}
	return host, nil
}

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledge

import (
	"net/url"
	"strings"
)

func (s *noteScanner) scanLinks(seg []byte, base int64, cut int) {
	i := 0
	if s.linkOffset > base {
		i = int(s.linkOffset - base)
	}
	for i < cut {
		if seg[i] == '\\' {
			s.linkEscaped = !s.linkEscaped
			i++
			continue
		}
		escaped := s.linkEscaped
		s.linkEscaped = false
		start := i
		// A backslash before the "!" makes only that character plain text; the
		// "[" after it still opens an ordinary link.
		embed := !escaped && seg[i] == '!' && i+1 < len(seg) && seg[i+1] == '['
		if embed {
			start++
		}
		if seg[start] != '[' {
			i++
			continue
		}
		if start+1 < len(seg) && seg[start+1] == '[' {
			l, next, nested := parseWikilink(seg, start, base, embed, s.line)
			l.uncertain = l.uncertain || s.nestedWiki
			s.nestedWiki = nested
			if !escaped && (!l.uncertain || l.Target != "") {
				l.frontmatter = s.inFrontmatter
				s.links = append(s.links, l)
			}
			i = next
			continue
		}
		l, next, ok := parseMarkdownLink(seg, start, base, embed, s.line)
		if ok {
			if !escaped {
				l.frontmatter = s.inFrontmatter
				s.links = append(s.links, l)
			}
			i = next
			continue
		}
		i = start + 1
	}
	s.linkOffset = base + int64(i)
}

// parseWikilink reads the target and records its range before trimming any
// alias or anchor. The table escape belongs to the separator, not to the path.
func parseWikilink(seg []byte, start int, base int64, embed bool, line int) (Link, int, bool) {
	rawStart := start
	if embed {
		rawStart--
	}
	limit := min(len(seg), rawStart+maxLinkBytes)
	innerStart := start + 2
	end, next := limit, limit
	nested := false
	for i := innerStart; i < limit; i++ {
		if i+1 < limit && seg[i] == ']' && seg[i+1] == ']' {
			end, next = i, i+2
			break
		}
		if seg[i] == '[' && i+1 < limit && seg[i+1] == '[' {
			// The nested opener may itself name a note. Leave it for the
			// scanner, but do not trust either spelling's rewrite range.
			end, next, nested = i, i, true
			break
		}
	}
	inner := string(seg[innerStart:end])
	l := Link{Kind: LinkWikilink, Embed: embed, Raw: string(seg[rawStart:next]),
		Line: line, Offset: base + int64(rawStart), uncertain: nested || end == limit}
	if bar := strings.IndexByte(inner, '|'); bar >= 0 {
		l.Alias = strings.TrimSpace(inner[bar+1:])
		inner = inner[:bar]
		if (len(inner)-len(strings.TrimRight(inner, `\`)))%2 != 0 {
			inner = inner[:len(inner)-1]
		}
	}
	if part, anchor, found := strings.Cut(inner, "#"); found {
		inner = part
		l.setAnchor(anchor)
	}
	left, right := linkTargetBounds(inner)
	l.Target = inner[left:right]
	if strings.ContainsAny(l.Target, "[]") || strings.HasSuffix(l.Target, `\`) {
		// The text may contain a broken delimiter rather than a path byte.
		// Keep the plausible name for the planner, not an editable span.
		l.Target = strings.TrimSpace(strings.Trim(l.Target, "[]\\"))
		l.uncertain = true
	}
	l.targetStart, l.targetEnd = innerStart-rawStart+left, innerStart-rawStart+right
	return l, next, nested
}

func (l *Link) setAnchor(anchor string) {
	if strings.HasPrefix(anchor, "^") {
		l.BlockID = strings.TrimSpace(anchor[1:])
	} else {
		l.Heading = strings.TrimSpace(anchor)
	}
}

func linkTargetBounds(s string) (int, int) {
	target := strings.TrimSpace(s)
	if target == "" {
		return 0, 0
	}
	start := strings.Index(s, target)
	return start, start + len(target)
}

// parseMarkdownLink recognises inline links and embeds, not reference links.
// A label without a following '(' is ordinary text, not an uncertain link.
func parseMarkdownLink(seg []byte, start int, base int64, embed bool, line int) (Link, int, bool) {
	rawStart := start
	if embed {
		rawStart--
	}
	limit := min(len(seg), rawStart+maxLinkBytes)
	textEnd := markdownLabelEnd(seg[:limit], start)
	if textEnd < 0 || textEnd+1 >= limit || seg[textEnd+1] != '(' {
		return Link{}, 0, false
	}
	dest := markdownDestination(seg[textEnd+2 : limit])
	if dest.pathStart == dest.pathEnd {
		return Link{}, 0, false
	}
	pathStart, pathEnd := textEnd+2+dest.pathStart, textEnd+2+dest.pathEnd
	target := unescapeMarkdown(string(seg[pathStart:pathEnd]))
	if isExternalTarget(target) {
		return Link{}, 0, false
	}
	if decoded, err := url.PathUnescape(target); err == nil {
		target = decoded
	}
	if strings.TrimSpace(target) == "" {
		return Link{}, 0, false
	}
	next := textEnd + 2 + dest.end
	l := Link{Kind: LinkMarkdown, Embed: embed, Raw: string(seg[rawStart:next]),
		Alias: strings.TrimSpace(string(seg[start+1 : textEnd])), Target: target,
		Line: line, Offset: base + int64(rawStart),
		targetStart: pathStart - rawStart, targetEnd: pathEnd - rawStart,
		angled: dest.angled, uncertain: !dest.complete}
	l.setAnchor(unescapeMarkdown(dest.anchor))
	return l, next, true
}

func markdownLabelEnd(s []byte, start int) int {
	depth := 0
	for i := start; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

type destinationSpan struct {
	pathStart, pathEnd, end int
	anchor                  string
	angled, complete        bool
}

// markdownDestination locates the path in the bytes after '(' and checks the
// syntax around it. It keeps a plausible path even if the closing syntax is
// incomplete, so the rename can name the note without touching it.
func markdownDestination(s []byte) destinationSpan {
	i := skipLinkSpace(s, 0)
	d := destinationSpan{end: len(s)}
	if i < len(s) && s[i] == '<' {
		d.angled = true
		i++
	}
	start := i
	anchor, depth := -1, 0
	for ; i < len(s); i++ {
		c := s[i]
		if c == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if c == '#' && anchor == -1 {
			anchor = i
		}
		if d.angled {
			if c == '>' {
				break
			}
			continue
		}
		if c == ')' && depth == 0 || linkSpace(c) {
			break
		}
		switch c {
		case '(':
			depth++
		case ')':
			depth--
		}
	}
	pathEnd := i
	if anchor != -1 {
		pathEnd, d.anchor = anchor, string(s[anchor+1:i])
	}
	left, right := linkTargetBounds(string(s[start:pathEnd]))
	d.pathStart, d.pathEnd = start+left, start+right
	if i == len(s) || depth != 0 {
		return d
	}
	if d.angled {
		i++ // closing angle bracket
	}
	if end, ok := markdownDestinationEnd(s, i); ok {
		d.end, d.complete = end, true
	} else {
		// A malformed title need not consume a later, independently
		// recognisable link on the same line.
		d.end = i
	}
	return d
}

func markdownDestinationEnd(s []byte, from int) (int, bool) {
	i := skipLinkSpace(s, from)
	if i == len(s) {
		return 0, false
	}
	if s[i] == ')' {
		return i + 1, true
	}
	if i == from {
		return 0, false // a title must be separated by whitespace
	}
	end := s[i]
	switch end {
	case '(', '\'', '"':
		if end == '(' {
			end = ')'
		}
	default:
		return 0, false
	}
	for i++; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			continue
		}
		if s[i] == end {
			i = skipLinkSpace(s, i+1)
			return i + 1, i < len(s) && s[i] == ')'
		}
	}
	return 0, false
}

func linkSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' }

func skipLinkSpace(s []byte, i int) int {
	for i < len(s) && linkSpace(s[i]) {
		i++
	}
	return i
}

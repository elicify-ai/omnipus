// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledge

import (
	"sort"
	"strings"
)

func stripBlockQuotes(line string) (string, int) {
	depth := 0
	for {
		trim := strings.TrimLeft(line, " ")
		if len(line)-len(trim) > 3 || !strings.HasPrefix(trim, ">") {
			return line, depth
		}
		depth++
		line = trim[1:]
		if len(line) > 0 && linkSpace(line[0]) {
			line = line[1:]
		}
	}
}

// listContent identifies the first content byte of a Markdown list item. Its
// column also tells us how much to strip from subsequent lines in that item
// before looking for a code fence.
func listContent(line string) int {
	trim := strings.TrimLeft(line, " ")
	i := len(line) - len(trim)
	if i > 3 || i == len(line) {
		return 0
	}
	if strings.ContainsRune("-+*", rune(line[i])) {
		i++
	} else {
		start := i
		for i < len(line) && line[i] >= '0' && line[i] <= '9' {
			i++
		}
		if i == start || i-start > 9 || i == len(line) || line[i] != '.' && line[i] != ')' {
			return 0
		}
		i++
	}
	if i == len(line) || !linkSpace(line[i]) {
		return 0
	}
	return i + 1
}

func codeIndented(line string) bool {
	for i := 0; i < len(line); i++ {
		if line[i] == '\t' || i == 3 && line[i] == ' ' {
			return true
		}
		if line[i] != ' ' {
			break
		}
	}
	return false
}

type tickRun struct {
	start   int64
	length  int
	escaped bool // outside code, an odd backslash escapes the first tick
}

// inlineCodeScan records delimiter positions, not paragraph text. A run only
// starts code if a same-length closer exists in the same paragraph. Inside
// code, backslashes are literal and do not escape the closing run.
type inlineCodeScan struct {
	runs              []tickRun
	pending           tickRun
	escaped, overflow bool
}

// Bound the delimiter records for one paragraph. If the budget is exceeded,
// keep all its link candidates as uncertain rather than rewriting the paragraph.
const maxInlineRuns = 1 << 16

func (s *inlineCodeScan) feed(piece []byte, base int64) {
	for i, c := range piece {
		if c == '`' {
			if s.pending.length == 0 {
				s.pending = tickRun{start: base + int64(i), escaped: s.escaped}
			}
			s.pending.length++
			s.escaped = false
			continue
		}
		s.endRun()
		s.escaped = c == '\\' && !s.escaped
	}
}

func (s *inlineCodeScan) endRun() {
	if s.pending.length != 0 {
		if len(s.runs) < maxInlineRuns {
			s.runs = append(s.runs, s.pending)
		} else {
			s.overflow = true
		}
		s.pending = tickRun{}
	}
}

func (s *inlineCodeScan) endLine() {
	s.endRun()
	s.escaped = false
}

func (s *inlineCodeScan) filter(links []Link, paragraphStart int) []Link {
	s.endLine()
	runs, overflow := s.runs, s.overflow
	s.runs, s.overflow = s.runs[:0], false
	paragraph := links[paragraphStart:]
	if overflow {
		for i := range paragraph {
			paragraph[i].uncertain = true
		}
		return links
	}
	if len(runs) < 2 || len(paragraph) == 0 || paragraph[len(paragraph)-1].Offset < runs[0].start {
		return links
	}
	i := paragraphStart + sort.Search(len(paragraph), func(i int) bool { return paragraph[i].Offset >= runs[0].start })
	// Compute the first possible closer for each run. An unmatched run is
	// ordinary text; it cannot swallow an independently matched later span.
	next := make([]int, len(runs))
	last := make(map[int]int)
	for r := len(runs) - 1; r >= 0; r-- {
		n := runs[r].length
		if runs[r].escaped {
			n--
		}
		next[r] = last[n] // zero means none: a closer's index is always > 0
		last[runs[r].length] = r
	}

	out := links[:i]
	for j := 0; j < len(runs) && i < len(links); j++ {
		closer := next[j]
		if closer == 0 {
			continue
		}
		start := runs[j].start
		if runs[j].escaped {
			start++
		}
		for i < len(links) && links[i].Offset < start {
			out = append(out, links[i])
			i++
		}
		end := runs[closer].start + int64(runs[closer].length)
		for i < len(links) && links[i].Offset < end {
			i++
		}
		j = closer
	}
	out = append(out, links[i:]...)
	clear(links[len(out):])
	return out
}

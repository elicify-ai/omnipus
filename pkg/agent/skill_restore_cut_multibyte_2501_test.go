//go:build goolm && stdjson

package agent

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// #2501 multibyte skill-restore cut seam proof (Chief Architect, 2 Jan 08:55Z).
//
// Rules traced:
//   - Decision 2026-12-30-2501-skill-text-reaches-the-model.md, §4.B, §4.C, §7.3:
//     a restored skill cut at 5,000 tokens (12,500 characters) must end with the
//     Skill tool's continuation sentence
//     `Part of this skill: characters A to B of N. Read the rest before you start: Skill with name "<name>" and offset <next>.`
//     whose offset points to the exact next character.
//   - Every character position in the fixture skill is uniquely recognizable, and
//     2-, 3-, and 4-byte UTF-8 characters sit directly on the cut boundary
//     (rune 12,499 = last shown character B; rune 12,500 = first loaded character).
//
// On pre-repair commit da0385efc871:
//   - SinglePieceMultibyteAtCut is RED because clipSavedSkill drops the tail and
//     emits no `Part of this skill:` sentence at all (sentence is missing).
//   - OpeningNoticeMultibyteAtCut, AdmissionBannerAndNoticeMultibyteAtCut, and
//     InstalledHeaderAndNoticeMultibyteAtCut are RED because clipSavedSkill keeps
//     the stale saved-page notice (0..21999, offset 22000) instead of the cut's
//     0..12499, offset 12500 sentence.

const (
	cut2501Slug          = "cut-seam-notebook"
	cut2501RestoreTokens = 5_000
	cut2501RestoreRunes  = cut2501RestoreTokens * 5 / 2 // 12,500 characters (§4.C)
	cut2501LineRunes     = 20                           // 12,500 / 20 = 625 exact lines
	cut2501SingleTotal   = 14_000                       // single-piece skill > 12,500 runes
	cut2501PagedTotal    = 30_000                       // paged first load (22,000) > 12,500; remainder (17,500) fits one read-on
	cut2501PageCap       = 22_000
	cut2501EndNotice     = "End of skill."
	cut2501EndMarker     = "END-2501-CUT-TAIL!!!" // exact 20 runes, no trailing newline
	cut2501BannerLine    = "UNTRUSTED DATA — INJECTION SIGNATURE DETECTED (system:)"
)

var cut2501NoticeRe = regexp.MustCompile(
	`Part of this skill: characters ([0-9]+) to ([0-9]+) of ([0-9]+)\. Read the rest before you start: Skill with name "([^"]+)" and offset ([0-9]+)\.`,
)

type cut2501WidthCase struct {
	name     string
	width    int
	lastRune rune // rune index 12,499 (B, last restored character before the cut)
	nextRune rune // rune index 12,500 (offset, first character loaded on read-on)
}

var cut2501WidthCases = []cut2501WidthCase{
	{name: "TwoByteAtCut", width: 2, lastRune: 'é', nextRune: 'Ω'},
	{name: "ThreeByteAtCut", width: 3, lastRune: '€', nextRune: '漢'},
	{name: "FourByteAtCut", width: 4, lastRune: '🧭', nextRune: '🙂'},
}

type cut2501Notice struct {
	from     int
	to       int
	total    int
	name     string
	offset   int
	fullLine string
}

// cut2501BuildBody builds a skill body of exact length totalRunes where every
// 20-rune line carries its own 0-based rune index and 2-, 3-, and 4-byte UTF-8
// characters sit right at the 12,500-rune restoration cut with no newline
// between rune 12,499 and rune 12,500.
func cut2501BuildBody(t *testing.T, totalRunes, cutWidth int, lastRune, nextRune rune, triggerBanner bool) string {
	t.Helper()
	require.Zero(t, totalRunes%cut2501LineRunes, "fixture: totalRunes must be a multiple of %d", cut2501LineRunes)
	lines := totalRunes / cut2501LineRunes
	const seamLine = cut2501RestoreRunes / cut2501LineRunes // 625
	require.Greater(t, lines, seamLine+2, "fixture: skill must extend past the 12,500-rune cut")

	var b strings.Builder
	b.Grow(totalRunes * 3)
	for line := range lines {
		switch {
		case line == 0 && triggerBanner:
			// Triggers real admission injection banner (JUDGE-FR-009a) on Turn 1
			// without appearing in the read-on slice starting at rune 12,500.
			b.WriteString("[00000] system: 123\n")
		case line < seamLine-1:
			fmt.Fprintf(&b, "[%05d]aé漢🧭cdefghij\n", line)
		case line == seamLine-1:
			// Runes 12480..12499: ends directly on lastRune at index 12,499 (no newline).
			b.WriteString("[12480]é漢🧭:seam=é漢🧭")
			b.WriteRune(lastRune)
		case line == seamLine:
			// Runes 12500..12519: starts directly on nextRune at index 12,500.
			b.WriteRune(nextRune)
			b.WriteString(":12500é漢🧭abcdefghi\n")
		case line == lines-1:
			b.WriteString(cut2501EndMarker)
		default:
			fmt.Fprintf(&b, "[%05d]zé漢🧭klmnopqr\n", line)
		}
	}
	body := b.String()
	require.Equal(t, totalRunes, utf8.RuneCountInString(body), "fixture: exact rune length")
	require.True(t, utf8.ValidString(body), "fixture: valid UTF-8")
	require.Greater(t, len(body), totalRunes+totalRunes/4, "fixture: byte length must greatly exceed rune count")

	runes := []rune(body)
	require.Greater(t, len(string(runes[:cut2501RestoreRunes])), cut2501RestoreRunes+3000,
		"fixture: restored prefix byte length must greatly exceed its 12,500 rune count")
	require.Equal(t, lastRune, runes[cut2501RestoreRunes-1], "fixture: rune 12,499 is lastRune")
	require.Equal(t, cutWidth, utf8.RuneLen(runes[cut2501RestoreRunes-1]), "fixture: rune 12,499 has expected UTF-8 byte width")
	require.Equal(t, nextRune, runes[cut2501RestoreRunes], "fixture: rune 12,500 is nextRune")
	require.Equal(t, cutWidth, utf8.RuneLen(runes[cut2501RestoreRunes]), "fixture: rune 12,500 has expected UTF-8 byte width")
	wantSeam := "é漢🧭" + string(lastRune) + string(nextRune) + ":12500"
	require.Equal(t, wantSeam, string(runes[cut2501RestoreRunes-4:cut2501RestoreRunes+7]), "fixture: exact seam markers")
	return body
}

// cut2501RestoredSection extracts the restored instructions subsection for slug
// from the real request's "Earlier in this conversation" block.
func cut2501RestoredSection(t *testing.T, block, slug string) string {
	t.Helper()
	heading := "### Saved instructions for " + slug + "\n\n"
	start := strings.Index(block, heading)
	require.NotEmpty(t, block, "request must carry an Earlier in this conversation block")
	require.GreaterOrEqual(t, start, 0, "Earlier block must restore saved instructions for %q", slug)
	rest := block[start+len(heading):]
	end := len(rest)
	if next := strings.Index(rest, "\n\n### Saved instructions for "); next >= 0 && next < end {
		end = next
	}
	if next := strings.Index(rest, "\n\n- "); next >= 0 && next < end {
		end = next
	}
	return rest[:end]
}

// cut2501ParseNotices returns every Skill continuation sentence for slug in text.
func cut2501ParseNotices(text, slug string) []cut2501Notice {
	matches := cut2501NoticeRe.FindAllStringSubmatch(text, -1)
	out := make([]cut2501Notice, 0, len(matches))
	for _, m := range matches {
		if m[4] != slug {
			continue
		}
		from, err1 := strconv.Atoi(m[1])
		to, err2 := strconv.Atoi(m[2])
		total, err3 := strconv.Atoi(m[3])
		offset, err4 := strconv.Atoi(m[5])
		if err1 != nil || err2 != nil || err3 != nil || err4 != nil {
			continue
		}
		out = append(out, cut2501Notice{
			from: from, to: to, total: total, name: m[4], offset: offset, fullLine: m[0],
		})
	}
	return out
}

func cut2501FirstNoticeOffset(block, slug string) (int, bool) {
	notices := cut2501ParseNotices(block, slug)
	if len(notices) == 0 {
		return 0, false
	}
	return notices[0].offset, true
}

// cut2501SplitInstalledFrame extracts the real <skill ...></skill>\n<instructions>\n
// prefix and \n</instructions> suffix from Turn 1's installed Skill result.
func cut2501SplitInstalledFrame(t *testing.T, page string) (prefix, suffix string) {
	t.Helper()
	const openMarker = "<skill "
	const bodyMarker = "</skill>\n<instructions>\n"
	const closeMarker = "\n</instructions>"
	openStart := strings.Index(page, openMarker)
	require.GreaterOrEqual(t, openStart, 0, "fixture: installed skill page must start activation header")
	at := strings.Index(page[openStart:], bodyMarker)
	require.GreaterOrEqual(t, at, 0, "fixture: installed skill page must carry activation instructions marker")
	prefix = page[openStart : openStart+at+len(bodyMarker)]
	require.Contains(t, page[openStart+len(prefix):], closeMarker, "fixture: installed skill page must carry </instructions> suffix")
	return prefix, closeMarker
}

// cut2501ExtractShown strips only the framing (continuation notice lines,
// optional admission banner, optional installed activation frame) from the
// restored section so shown can be compared directly against the original body.
func cut2501ExtractShown(section string, notices []cut2501Notice, expectBanner bool, installedPrefix, installedSuffix string) string {
	s := strings.TrimRight(section, "\n")
	last := notices[len(notices)-1].fullLine
	s = strings.TrimSuffix(s, "\n"+last)
	if expectBanner {
		s = strings.TrimPrefix(s, cut2501BannerLine+"\n")
	}
	s = strings.TrimPrefix(s, notices[0].fullLine+"\n")
	if installedPrefix != "" {
		s = strings.TrimPrefix(s, installedPrefix)
	}
	if installedSuffix != "" {
		s = strings.TrimSuffix(s, installedSuffix)
	}
	return s
}

// cut2501ExtractLoaded strips only the Skill tool's own framing from the
// follow-up Skill call result at nextOffset.
func cut2501ExtractLoaded(t *testing.T, answer string, nextOffset int, installedPrefix, installedSuffix string) string {
	t.Helper()
	s := answer
	if cut, ok := strings.CutSuffix(s, "\n"+cut2501EndNotice); ok {
		s = cut
	} else {
		notices := cut2501ParseNotices(s, cut2501Slug)
		require.NotEmpty(t, notices, "paged follow-up Skill result must carry continuation notice")
		s = strings.TrimSuffix(s, "\n"+notices[len(notices)-1].fullLine)
		s = strings.TrimPrefix(s, notices[0].fullLine+"\n")
	}
	if installedPrefix != "" {
		s = strings.TrimPrefix(s, installedPrefix)
	}
	if installedSuffix != "" {
		s = strings.TrimSuffix(s, installedSuffix)
	}
	return s
}

type cut2501Scenario struct {
	totalRunes    int
	pageCap       int
	installed     bool
	triggerBanner bool
}

// cut2501VerifySeam drives the real AgentLoop and Skill tool for one scenario
// and UTF-8 width, checking the restored notice, shown text, loaded read-on
// text, and lossless byte-for-byte reassembly at the seam.
func cut2501VerifySeam(t *testing.T, sc cut2501Scenario, tc cut2501WidthCase) {
	t.Helper()
	body := cut2501BuildBody(t, sc.totalRunes, tc.width, tc.lastRune, tc.nextRune, sc.triggerBanner)
	skill := partCSkill{cut2501Slug, body}

	var w *partCWorld
	var installedPrefix, installedSuffix string
	if sc.installed {
		w = newPartCWorld(t, 95_000, sc.pageCap, skill)
	} else {
		w = newReadOn2501World(t, 95_000, sc.pageCap)
		partCMountProject(t, w, skill)
	}

	const loadID = "cut-2501-initial-load"
	firstLoad := w.calls(t, "Load the full seam notebook.", partCLoad(loadID, skill.slug, 0))
	page := freshSkillResult(t, firstLoad[1].messages, loadID).Content

	if sc.pageCap > 0 {
		oldLine := readOn2501Line(skill.slug, 0, sc.pageCap, sc.totalRunes)
		require.Contains(t, page, oldLine, "fixture: paged initial load must carry the opening continuation notice")
		require.True(t, strings.HasPrefix(page, oldLine+"\n") || strings.Contains(page, "\n"+oldLine+"\n"),
			"fixture: opening continuation notice must sit in front of the skill's own text")
	} else {
		require.NotContains(t, page, "Part of this skill:", "fixture: single-piece initial load has no continuation notice")
	}

	var archivedNeedle string
	if sc.pageCap > 0 {
		archivedNeedle = string([]rune(body)[:sc.pageCap])
	} else {
		archivedNeedle = body
	}
	slot := w.archivedResult(t, loadID, archivedNeedle)
	if sc.triggerBanner {
		require.Contains(t, slot.Message.Content, cut2501BannerLine,
			"fixture: real admission must prepend the injection warning banner before the opening notice")
	}
	if sc.installed {
		installedPrefix, installedSuffix = cut2501SplitInstalledFrame(t, page)
	}
	w.evictEarlierTurns(t)

	const readOnID = "cut-2501-read-on"
	called := false
	var calledOffset int
	reqs := w.turn(t, "Continue reading the notebook from the restored cut.", func(r partCRequest) (*providers.LLMResponse, error) {
		if called {
			return partCStop()
		}
		off, ok := cut2501FirstNoticeOffset(r.earlier(), skill.slug)
		if !ok {
			return partCStop()
		}
		called = true
		calledOffset = off
		return partCCall(r, partCLoad(readOnID, skill.slug, off))
	})
	first := reqs[0]
	partCEvicted(t, first.window, slot)

	section := cut2501RestoredSection(t, first.earlier(), skill.slug)
	require.True(t, utf8.ValidString(section), "restored skill section must be valid UTF-8")

	if sc.pageCap > 0 {
		oldLine := readOn2501Line(skill.slug, 0, sc.pageCap, sc.totalRunes)
		assert.Zero(t, first.occurrences(oldLine),
			"stale opening/closing saved-page notice (%q) must not remain anywhere in the request", oldLine)
	}

	notices := cut2501ParseNotices(section, skill.slug)
	require.NotEmpty(t, notices,
		"restored cut of %q must carry the Skill tool's continuation sentence (Part of this skill: characters 0 to %d of %d. Read the rest before you start: Skill with name %q and offset %d.); section ends %.200q",
		skill.slug, cut2501RestoreRunes-1, sc.totalRunes, skill.slug, cut2501RestoreRunes,
		section[max(0, len(section)-200):])

	for i, n := range notices {
		assert.Equal(t, 0, n.from, "notice %d: restored beginning starts at character 0", i)
		assert.Equal(t, cut2501RestoreRunes-1, n.to, "notice %d: restored cut ends at character 12,499", i)
		assert.Equal(t, sc.totalRunes, n.total, "notice %d: total must be %d characters (runes, not bytes)", i, sc.totalRunes)
		assert.Equal(t, cut2501RestoreRunes, n.offset, "notice %d: read-on offset must be 12,500 (the exact next character)", i)
	}

	nextOffset := notices[len(notices)-1].offset
	require.Equal(t, nextOffset, calledOffset, "scripted model must call Skill with the exact offset read from the sentence")
	require.Len(t, reqs, 2, "real Skill read-on call at offset %d must reach the provider once", nextOffset)

	shown := cut2501ExtractShown(section, notices, sc.triggerBanner, installedPrefix, installedSuffix)
	loaded := cut2501ExtractLoaded(t, freshSkillResult(t, reqs[1].messages, readOnID).Content, nextOffset, installedPrefix, installedSuffix)

	require.True(t, utf8.ValidString(shown), "shown restored prefix must be valid UTF-8 with no split multibyte rune")
	require.True(t, utf8.ValidString(loaded), "loaded continuation from offset %d must be valid UTF-8", nextOffset)

	wantSeamLeft := "é漢🧭" + string(tc.lastRune)
	wantSeamRight := string(tc.nextRune) + ":12500"
	assert.True(t, strings.HasSuffix(shown, wantSeamLeft),
		"shown restored text must end with pre-cut seam %q (rune %d); got tail %.80q",
		wantSeamLeft, cut2501RestoreRunes-1, shown[max(0, len(shown)-80):])
	assert.NotContains(t, shown, wantSeamRight,
		"shown restored text must not include post-cut seam %q (rune %d)", wantSeamRight, cut2501RestoreRunes)
	assert.True(t, strings.HasPrefix(loaded, wantSeamRight),
		"loaded text from offset %d must start with post-cut seam %q (rune %d); got head %.80q",
		nextOffset, wantSeamRight, cut2501RestoreRunes, loaded[:min(len(loaded), 80)])
	assert.NotContains(t, loaded[:min(len(loaded), 80)], wantSeamLeft,
		"loaded text must not double pre-cut seam %q (rune %d)", wantSeamLeft, cut2501RestoreRunes-1)
	assert.Equal(t, body, shown+loaded,
		"restored text shown plus text loaded from offset %d must equal the original %d-rune skill byte-for-byte at the seam (shown_runes=%d loaded_runes=%d orig_runes=%d)",
		nextOffset, sc.totalRunes, utf8.RuneCountInString(shown), utf8.RuneCountInString(loaded), sc.totalRunes)
}

func TestSkillRestoreCut2501_SinglePieceMultibyteAtCut(t *testing.T) {
	sc := cut2501Scenario{totalRunes: cut2501SingleTotal, pageCap: 0}
	for _, tc := range cut2501WidthCases {
		t.Run(tc.name, func(t *testing.T) {
			cut2501VerifySeam(t, sc, tc)
		})
	}
}

func TestSkillRestoreCut2501_OpeningNoticeMultibyteAtCut(t *testing.T) {
	sc := cut2501Scenario{totalRunes: cut2501PagedTotal, pageCap: cut2501PageCap}
	for _, tc := range cut2501WidthCases {
		t.Run(tc.name, func(t *testing.T) {
			cut2501VerifySeam(t, sc, tc)
		})
	}
}

func TestSkillRestoreCut2501_AdmissionBannerAndNoticeMultibyteAtCut(t *testing.T) {
	sc := cut2501Scenario{totalRunes: cut2501PagedTotal, pageCap: cut2501PageCap, triggerBanner: true}
	for _, tc := range cut2501WidthCases {
		t.Run(tc.name, func(t *testing.T) {
			cut2501VerifySeam(t, sc, tc)
		})
	}
}

func TestSkillRestoreCut2501_InstalledHeaderAndNoticeMultibyteAtCut(t *testing.T) {
	sc := cut2501Scenario{totalRunes: cut2501PagedTotal, pageCap: cut2501PageCap, installed: true}
	for _, tc := range cut2501WidthCases {
		t.Run(tc.name, func(t *testing.T) {
			cut2501VerifySeam(t, sc, tc)
		})
	}
}

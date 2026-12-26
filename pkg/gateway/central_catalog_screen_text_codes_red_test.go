//go:build goolm && stdjson

package gateway

// Issue #2301 point 2 — internal codes are shown on screen. Oracle:
// docs/internal/specs/skills-tools-redesign-spec.md FR-053: "No on-screen
// text MUST name a retired agent, an issue number, a requirement tag or
// 'contact support'"; the issue names the seen offenders (ADR-068, ADR-084,
// ADR-088, GOAL-FR-021 in tool descriptions; "(W1)" up to "(W18)" in
// built-in skill display names) and its "Done when" asks for a test that
// fails when a tool description or a built-in skill's name or description
// carries such a code — over the COMPLETE real catalog, not a sample.
//
// The complete real catalog is exactly what this page shows:
//   - the Tools tab reads GET /api/v1/tools, assembled in ONE place,
//     buildCentralBuiltinRegistry (system + general + browser + knowledge +
//     grep families) — this test exercises that same function boot calls;
//   - the Skills tab reads the skills loader's display label and description
//     (SkillInfo.Name, SkillInfo.Description) for the built-in set shipped
//     in the binary (DefaultSkillNames), materialized with the loader's own
//     export path and read the way the skills REST handler reads them.
//
// The pattern covers the requirement- and decision-tag families this
// repository actually writes (ADR-n, NFR-n, GOAL-FR-n, JUDGE-FR-n, ES-FR-n,
// FR-n, US-n, ST-n, SC-n, DOC-n, C-n, and the "(Wn)" rider tags). Named
// assumption for review: tags in this grammar are uppercase; ordinary
// technical tokens that merely look similar (SHA-256, UTF-8, ISO-8601,
// x86-64, W3C, IPv6) must NOT match, and the self-check below pins both
// sides so the pattern cannot silently rot in either direction.
//
// The descriptions are also what the model reads; this test only reads. The
// wording change itself is the developer's work.

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/require"
)

// requirementCodePattern matches a requirement or decision tag in text a
// person reads. One alternative per family; word boundaries on both ends so
// normal words never match.
var requirementCodePattern = regexp.MustCompile(
	`\b(?:ADR|NFR|GOAL-FR|JUDGE-FR|ES-FR|FR|US|ST|SC|DOC|C)-\d{1,4}\b` +
		`|\(\s*W\s*\d{1,2}\s*\)` +
		`|\bW\d{1,2}\b`)

func firstRequirementCode(s string) string {
	return requirementCodePattern.FindString(s)
}

func TestCatalogTextShownOnScreenCarriesNoRequirementCodes(t *testing.T) {
	var offenders []string

	// Every builtin tool the process catalog offers: name and description.
	reg, counts := buildCentralBuiltinRegistry(nil)
	require.Positive(t, counts.system, "the system family must be in the catalog")
	require.Positive(t, counts.general, "the general family must be in the catalog")
	require.Positive(t, counts.browser, "the browser family must be in the catalog")
	require.Positive(t, counts.knowledge, "the knowledge family must be in the catalog")
	require.Positive(t, counts.grep, "the grep family must be in the catalog")
	for _, entry := range reg.Describe() {
		if match := firstRequirementCode(entry.Name); match != "" {
			offenders = append(offenders, fmt.Sprintf("tool %q name contains code %q", entry.Name, match))
		}
		if match := firstRequirementCode(entry.Description); match != "" {
			offenders = append(offenders, fmt.Sprintf("tool %q description contains code %q", entry.Name, match))
		}
	}
	require.Greater(t, len(reg.Describe()), 100,
		"the catalog must be the complete real one, not a sample")

	// Every built-in skill shipped in the binary: display label and
	// description, read through the loader the skills handler reads with.
	home := t.TempDir()
	skillsDir := filepath.Join(home, "skills")
	require.NoError(t, os.MkdirAll(skillsDir, 0o755), "setup: create the skills directory")
	names := skills.DefaultSkillNames()
	require.NotEmpty(t, names, "the binary ships built-in skills")
	for _, name := range names {
		require.NoError(t, skills.ExportEmbeddedPackage(name, filepath.Join(skillsDir, name)),
			"setup: materialize built-in skill %q", name)
	}
	listed := skills.NewSkillsLoader("", skillsDir, "").ListSkills()
	require.Len(t, listed, len(names), "every built-in skill loads")
	for _, info := range listed {
		if match := firstRequirementCode(info.Name); match != "" {
			offenders = append(offenders, fmt.Sprintf("skill %q display name contains code %q", info.ID, match))
		}
		if match := firstRequirementCode(info.Description); match != "" {
			offenders = append(offenders, fmt.Sprintf("skill %q description contains code %q", info.ID, match))
		}
	}

	require.Empty(t, offenders,
		"on-screen catalog text must carry no requirement or decision code (issue: the Tools and Skills tabs show them today):\n%s",
		strings.Join(offenders, "\n"))
}

func TestRequirementCodePatternCatchesTheTagFamiliesAndSkipsNormalWords(t *testing.T) {
	// Every family the issue and the spec's tag grammar name must be caught,
	// including a parenthesized rider tag and a bare one.
	for _, code := range []string{
		"ADR-068", "ADR-084", "GOAL-FR-021", "FR-053", "JUDGE-FR-087",
		"ES-FR-05", "NFR-2", "US-13", "ST-32", "SC-002", "DOC-015", "C-26",
		"(W1)", "(W7)", "(W18)", "W7",
	} {
		require.NotEmpty(t, firstRequirementCode(code), "the pattern must catch %q", code)
	}
	// Normal technical tokens that merely resemble a tag must not match.
	for _, normal := range []string{
		"SHA-256 checksum", "UTF-8", "ISO-8601", "x86-64", "Base64",
		"W3C standard", "IPv6", "Node 22", "OAuth 2.0", "C-3PO",
		"en-US locale", "Part 2", "Windows 11",
	} {
		require.Empty(t, firstRequirementCode(normal), "the pattern must not hit normal words: %q", normal)
	}
}

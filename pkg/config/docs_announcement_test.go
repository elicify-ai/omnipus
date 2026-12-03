// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type handbookPage struct {
	name string
	body string
}

// readHandbookPageContaining resolves moved handbook content by what it says,
// rather than by a filename that can become stale during the next reorganisation.
// Internal design records are deliberately excluded: they are not documentation
// that a user or operator can reasonably be expected to find.
func readHandbookPageContaining(t *testing.T, root, statement string) handbookPage {
	t.Helper()
	docsRoot := filepath.Join(root, "docs")
	var match handbookPage
	err := filepath.WalkDir(docsRoot, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case "internal", "marketing", "plan":
				if path != docsRoot {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if filepath.Ext(path) != ".md" {
			return nil
		}
		body, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if strings.Contains(string(body), statement) {
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return relErr
			}
			match = handbookPage{name: filepath.ToSlash(rel), body: string(body)}
			return fs.SkipAll
		}
		return nil
	})
	if err != nil {
		t.Fatalf("search handbook for %q: %v", statement, err)
	}
	if match.name == "" {
		t.Fatalf("no user- or operator-facing handbook page contains %q; the reorganisation dropped a statement this test requires users to be told", statement)
	}
	return match
}

// These tests assert on the CONTENT of two operator-facing artefacts —
// CHANGELOG.md and the handbook page containing each guarded statement — because
// ARE the deliverable for a large part of it. An operator's entire model of
// what happened to their concurrency settings comes from the release note, and
// a wrong sentence there is a support burden that outlives the code.
//
// They live in pkg/config and reach the repository root through repoRoot (see
// no_per_agent_constant_test.go), since a Go test's working directory is its
// own package directory.

// TestDocs_NoComputedDefaultIsAnnounced.
//
// THE NEGATIVE HALF IS THE LOAD-BEARING ONE, and it is here because both the
// spec's own §0.6a and the ADR's D1.5c prescribed, IN WRITING, a release note
// saying "the macOS default moved 2 → 2000". That sentence is false in a
// specific and damaging way: it describes a capacity increase, so an operator
// reads it as "my Mac can now run two thousand agents" and plans accordingly.
// What actually happened is that the computed default was DELETED, and 2000 is
// a physical OS-thread backstop that no longer represents any claim about the
// machine. Writing the prescribed sentence is the single likeliest failure of
// this whole pass, which is why it is asserted against rather than trusted.
func TestDocs_NoComputedDefaultIsAnnounced(t *testing.T) {
	root := repoRoot(t)
	changelog := readRepoFile(t, filepath.Join(root, "CHANGELOG.md"))
	configPage := readHandbookPageContaining(t, root, "no longer a computed default")
	configDoc := configPage.body

	// --- The positive: both artefacts must SAY it. ---
	for _, doc := range []struct{ name, body string }{
		{"CHANGELOG.md", changelog},
		{configPage.name, configDoc},
	} {
		if !strings.Contains(doc.body, "no longer a computed default") {
			t.Errorf("%s does not contain the phrase \"no longer a computed default\". An operator whose concurrency behaviour changed has to be able to find out that it did, and why.", doc.name)
		}
		if !strings.Contains(doc.body, "max_parallel_agents") {
			t.Errorf("%s does not name performance.max_parallel_agents, so the note cannot be found by anyone searching for the setting they changed", doc.name)
		}
	}

	// --- The negative: neither may say the default MOVED. ---
	forbidden := []struct{ phrase, why string }{
		{"2 → 2000", "the prescribed \"the macOS default moved 2 → 2000\" sentence. It describes a capacity increase; an operator reads it as \"my Mac can now run two thousand agents\". The default was DELETED, and 2000 is an OS-thread backstop that makes no claim about the machine."},
		{"2 -> 2000", "the ASCII spelling of the same sentence"},
		{"default moved", "any \"the default moved\" phrasing — nothing moved, the computed default no longer exists"},
		{"new default is 2000", "2000 is not a default, it is a backstop"},
		{"default of 2000", "2000 is not a default, it is a backstop"},
	}
	for _, doc := range []struct{ name, body string }{
		{"CHANGELOG.md", changelog},
		{configPage.name, configDoc},
	} {
		lower := strings.ToLower(doc.body)
		for _, f := range forbidden {
			if strings.Contains(lower, strings.ToLower(f.phrase)) {
				t.Errorf("%s contains %q — %s", doc.name, f.phrase, f.why)
			}
		}
	}

	// The SPA's wording must match the release note's, or an operator reading
	// one and looking at the other concludes they are about different things.
	if !strings.Contains(configDoc, "automatic — bounded by available memory") {
		t.Errorf("%s does not quote the exact phrase the Settings panel renders. An operator who reads the doc and then looks at the UI must recognise what they are seeing.", configPage.name)
	}
}

// TestDocs_WindowsAcceptedGVisorSupported.
//
// Both hosts take the SAME ok=false code path and hold at the SAME floor, so
// the temptation to describe them together in one line is strong and the
// resulting sentence would be technically accurate. It would also be wrong
// where it matters: they are different KINDS of thing, and an operator needs to
// know which they are looking at.
//
//   - A Linux host with an unreadable /proc/meminfo is a SUPPORTED deployment
//     that happens to be unmeasurable. It is a consequence of a choice the
//     operator made (gVisor, distroless, hardened seccomp) and can unmake.
//   - Windows is unmeasurable because NOBODY WROTE THE READER. It is a gap in
//     this codebase, not a deployment choice, and no amount of RAM will change
//     it.
//
// Grouping them as one platform class tells a Windows operator their situation
// is a configuration they can fix. It is not.
func TestDocs_WindowsAcceptedGVisorSupported(t *testing.T) {
	root := repoRoot(t)
	changelog := readRepoFile(t, filepath.Join(root, "CHANGELOG.md"))
	configPage := readHandbookPageContaining(t, root, "supported deployment")
	configDoc := configPage.body

	for _, doc := range []struct{ name, body string }{
		{"CHANGELOG.md", changelog},
		{configPage.name, configDoc},
	} {
		lower := strings.ToLower(doc.body)

		// Windows: recorded as unsupported/degraded, not as a configuration.
		if !strings.Contains(lower, "windows") {
			t.Errorf("%s does not mention Windows at all. Its browser and concurrency behaviour is degraded there and an operator deploying on it is entitled to know before they find out.", doc.name)
			continue
		}
		if !strings.Contains(lower, "unsupported") {
			t.Errorf("%s does not record Windows as UNSUPPORTED. \"Degraded\" alone reads as a performance note; the point is that no reader exists and no configuration will produce one.", doc.name)
		}

		// gVisor / a /proc-less Linux host: recorded SEPARATELY, and as
		// supported.
		mentionsProcless := strings.Contains(lower, "gvisor") ||
			strings.Contains(lower, "/proc/meminfo") ||
			strings.Contains(lower, "procfs")
		if !mentionsProcless {
			t.Errorf("%s does not mention a /proc-less Linux host (gVisor, distroless, hardened seccomp) at all. It takes the same floor as Windows for a completely different reason, and an operator who sees the floor needs to know which of the two they are in.", doc.name)
		}
		if !strings.Contains(lower, "supported deployment") {
			t.Errorf("%s does not record the /proc-less Linux host as a SUPPORTED DEPLOYMENT. Left undistinguished it reads as the same class as Windows — which tells a Windows operator their gap is a configuration they can fix, and it is not.", doc.name)
		}

		// The two must be distinguishable in the text, not collapsed into one
		// "unsupported platforms" bucket. A single line naming both with one
		// verdict is the specific failure this test exists for.
		for _, collapsed := range []string{
			"windows and gvisor",
			"gvisor and windows",
			"windows, gvisor",
			"gvisor, windows",
		} {
			if strings.Contains(lower, collapsed) {
				t.Errorf("%s groups Windows and gVisor together (%q). They reach the same floor for different reasons and carry different verdicts; one sentence covering both cannot say that.", doc.name, collapsed)
			}
		}
	}
}

// TestDocs_UnmeasurableFloorRefusesToGrowNotToRun.
//
// The floor is the part of this change an operator is most likely to
// misunderstand, and the misunderstanding is expensive in both directions:
// reading it as "Omnipus does not work on Windows" is wrong, and reading it as
// "nothing changed" is also wrong. The docs must state the distinction, in
// words, not leave it to be inferred from a number.
//
// Round 21 (item 4), TEST-STALE re-aim: the page's floor paragraph was
// corrected by commit 8db0c04a0 ("docs: correct Settings guidance and
// document limits", #1519) to say what pkg/agent/admission.go has always
// implemented — memoryAdmissionCap holds concurrency at the floor of two
// when memory cannot be measured OR is above the pressure threshold, and
// applyMemoryCap lets memory only LOWER an operator's cap, so a larger
// configured value does not lift the floor. The pre-correction text ("Set
// performance.max_parallel_agents explicitly if the host can safely support
// more") described a way out the code does not give on such a host.
//
// Round 25 (item 15), second re-aim: the Settings round then rewrote the
// same paragraph on purpose (8c7def817) — same three facts, new words. This
// test pins the three load-bearing BEHAVIOURAL facts, not either page's
// exact sentence: the floor's value (two) stated in the floor sentence
// itself, an explicit smaller cap still applying, and a larger configured
// value not lifting the floor. The page is located by the grow-vs-run
// refusal clause, the one sentence that names the distinction this test
// exists for.
func TestDocs_UnmeasurableFloorRefusesToGrowNotToRun(t *testing.T) {
	root := repoRoot(t)
	configPage := readHandbookPageContaining(t, root, "refuses to grow, never to run")
	configDoc := configPage.body

	// Normalise markdown emphasis, code spans and whitespace so the assertion
	// is on the SENTENCE, not on how it happens to be marked up.
	normalised := strings.Join(strings.Fields(strings.NewReplacer("*", "", "`", "").Replace(configDoc)), " ")

	// The floor's value, stated as the count the operator experiences, in
	// the floor sentence itself. A weaker check (does "two" appear anywhere)
	// passes against a page that mentions two in an unrelated paragraph —
	// the same mutation that went green on the first attempt of the
	// pre-correction version of this test.
	if !strings.Contains(normalised, "floor of two turns") {
		t.Errorf("%s does not state the memory floor's value as a floor of two turns.\n\n"+
			"An operator seeing their third concurrent turn gated needs to recognise the behaviour as the documented floor rather than as a bug; "+
			"the value has to be stated in the floor sentence, not inferred.", configPage.name)
	}

	// The operator's explicit cap still applies when it is SMALLER — the
	// memory gate never RAISES what the operator asked for
	// (pkg/agent/admission.go::applyMemoryCap).
	if !strings.Contains(normalised, "set explicitly still applies") {
		t.Errorf("%s does not say that an explicit smaller cap still applies under the memory gate.\n\n"+
			"Without this clause an operator who deliberately configured 1 reads the floor sentence as \"the system will run two anyway\".", configPage.name)
	}

	// The cannot-bypass clause: a larger configured value does not lift the
	// memory gate on an unmeasurable or high-pressure host. First stated by
	// the 8db0c04a0 correction (the superseded sentence had offered a way
	// out the code does not give) and kept through the Settings rewrite.
	if !strings.Contains(normalised, "does not lift this floor") {
		t.Errorf("%s does not say that a larger configured value does not lift the memory floor.\n\n"+
			"The memory gate is the one cap an operator cannot configure their way out of on a host that cannot be measured or is under pressure "+
			"(pkg/agent/admission.go::memoryAdmissionCap); the docs must say so in words, because reading the floor as \"set the setting higher\" "+
			"sends the operator tuning a value that cannot help.", configPage.name)
	}
}

// TestDocs_ContainerBlindSpotIsDeclared.
//
// SC-030's A29 residual. The containerisation predicate deliberately does not
// treat a bare "0::/" cgroup path as a container, which means one real
// deployment shape — a cgroup-v2 pod in its own namespace, service links
// disabled, no /.dockerenv — gets no warning even though the condition applies
// to it. A blind spot nobody wrote down is one an operator discovers by being
// OOM-killed.
func TestDocs_ContainerBlindSpotIsDeclared(t *testing.T) {
	root := repoRoot(t)
	configPage := readHandbookPageContaining(t, root, "OMNIPUS_CONTAINERIZED")
	configDoc := configPage.body
	changelog := readRepoFile(t, filepath.Join(root, "CHANGELOG.md"))

	for _, doc := range []struct{ name, body string }{
		{configPage.name, configDoc},
		{"CHANGELOG.md", changelog},
	} {
		if !strings.Contains(doc.body, "OMNIPUS_CONTAINERIZED") {
			t.Errorf("%s does not name OMNIPUS_CONTAINERIZED. It is the ONLY coverage for a cgroup-v2 pod in its own namespace, so it is load-bearing rather than a convenience, and an operator cannot use an override they have never heard of.", doc.name)
		}
	}

	if !strings.Contains(strings.ToLower(configDoc), "cgroup-v2 pod in its own") {
		t.Errorf("%s does not describe the specific shape the container detection misses. \"Detection is best-effort\" is not actionable; naming the shape is.", configPage.name)
	}
}

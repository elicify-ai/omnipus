// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

// The turn's own working folder inside the data folder must keep a read+write
// grant, and must not be treated like an operator-added path when the data
// folder sits under a restricted prefix (a root install is the concrete case:
// the data folder then lives under /root).
//
// The restricted prefix is not /root here: SystemRestrictedPaths is a package
// variable and every test in this file appends a fresh temp folder to it and
// restores it with t.Cleanup, so the restricted-prefix shapes run without
// privileges and without touching any real system path. Because the package
// variable is mutated, nothing in this file may use t.Parallel.

import (
	"bytes"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// appendRestrictedPrefix adds prefix to SystemRestrictedPaths for the duration
// of one test. The caller must not use t.Parallel.
func appendRestrictedPrefix(t *testing.T, prefix string) {
	t.Helper()
	old := SystemRestrictedPaths
	SystemRestrictedPaths = append(append([]string(nil), old...), prefix)
	t.Cleanup(func() { SystemRestrictedPaths = old })
}

// restrictedPrefixFixture builds a data folder under a fresh restricted prefix
// (the stand-in for /root) and returns both paths. Everything is created on
// disk so symlink resolution can decide containment.
func restrictedPrefixFixture(t *testing.T) (prefix, home string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prefix = filepath.Join(base, "restricted-prefix")
	home = filepath.Join(prefix, "data")
	for _, dir := range []string{prefix, home} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	appendRestrictedPrefix(t, prefix)
	return prefix, home
}

// unrestrictedDataFixture builds a symlinked data folder OUTSIDE every
// restricted prefix: home is data-link -> data-real. Returns both spellings.
func unrestrictedDataFixture(t *testing.T) (home, realHome string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	realHome = filepath.Join(base, "data-real")
	home = filepath.Join(base, "data-link")
	if err := os.Mkdir(realHome, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realHome, home); err != nil {
		t.Fatal(err)
	}
	return home, realHome
}

// accessString renders a rule's access bits for failure messages.
func accessString(access uint64) string {
	var parts []string
	if access&AccessRead != 0 {
		parts = append(parts, "read")
	}
	if access&AccessWrite != 0 {
		parts = append(parts, "write")
	}
	if access&AccessExecute != 0 {
		parts = append(parts, "execute")
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, "+")
}

// workDirWriteRule returns the policy rule that grants the working folder
// itself — at the declared or the symlink-resolved spelling, never anything
// wider — with a write right. ok=false when no such rule exists; a read-only
// rule at the working folder is reported through found.
func workDirWriteRule(t *testing.T, policy SandboxPolicy, work string) (rule PathRule, ok, found bool) {
	t.Helper()
	want := []string{filepath.Clean(work)}
	if resolved, err := filepath.EvalSymlinks(work); err == nil {
		want = append(want, filepath.Clean(resolved))
	}
	for _, r := range policy.FilesystemRules {
		clean := filepath.Clean(r.Path)
		isWork := false
		for _, w := range want {
			if clean == w {
				isWork = true
			}
		}
		if !isWork {
			continue
		}
		found = true
		if r.Access&AccessWrite != 0 {
			return r, true, true
		}
	}
	return PathRule{}, false, found
}

// assertNoWriteWiderThanWorkDir fails when a write-carrying rule covers a
// strict ancestor of the working folder and is not the data-folder rule
// itself (the data folder carries its own write rule in every derivation,
// which is today's behaviour and not under test here). This is the "nothing
// wider" half of the exact-rule requirement.
func assertNoWriteWiderThanWorkDir(t *testing.T, policy SandboxPolicy, work, home string) {
	t.Helper()
	resolvedWork, err := filepath.EvalSymlinks(work)
	if err != nil {
		t.Fatalf("working folder %q must exist on disk to decide containment: %v", work, err)
	}
	resolvedHome, homeErr := filepath.EvalSymlinks(home)
	if homeErr != nil {
		t.Fatalf("data folder %q must exist on disk to decide containment: %v", home, homeErr)
	}
	exemptions := map[string]bool{
		filepath.Clean(home):         true,
		filepath.Clean(resolvedHome): true,
	}
	// Only ancestors INSIDE the data folder narrow the grant: the boot policy
	// grants the OS temp dir ($TMPDIR) long before this change, and a write
	// rule there is an ancestor only because fixtures live under the OS temp
	// dir. The width property is about the data folder's own chain
	// (workspaces, w1, …); non-widening of the restricted prefix itself is
	// asserted by the operator-path and shared-folder cases with exact-access
	// checks instead.
	inHomeTree := func(clean string) bool {
		return pathIsUnder(clean, filepath.Clean(home)) || pathIsUnder(clean, filepath.Clean(resolvedHome))
	}
	for _, r := range policy.FilesystemRules {
		if r.Access&AccessWrite == 0 {
			continue
		}
		clean := filepath.Clean(r.Path)
		if exemptions[clean] {
			continue
		}
		if clean == filepath.Clean(work) || clean == filepath.Clean(resolvedWork) {
			continue
		}
		if pathIsUnder(filepath.Clean(resolvedWork), clean) && inHomeTree(clean) {
			t.Errorf("write rule at %q covers an ancestor of the working folder inside the data "+
				"folder: the grant must be exactly the working folder, nothing wider", r.Path)
		}
	}
}

// assertNoWriteAt fails when any rule at exactly path carries a write right.
func assertNoWriteAt(t *testing.T, policy SandboxPolicy, path string) {
	t.Helper()
	for _, r := range policy.FilesystemRules {
		if filepath.Clean(r.Path) == filepath.Clean(path) && r.Access&AccessWrite != 0 {
			t.Errorf("rule at %q carries write (%s); it must stay read-only", r.Path, accessString(r.Access))
		}
	}
}

// The turn's working folder inside the data folder gets exactly one read+write
// rule for itself when the data folder is under a restricted prefix, and the
// grant is not wider than the working folder. Fails before the fix: the working
// folder passes through the operator path list and comes back read-only.
func TestDeriveKernelPolicy_WorkDirUnderRestrictedDataFolderCarriesReadWrite(t *testing.T) {
	_, home := restrictedPrefixFixture(t)
	work := filepath.Join(home, "workspaces", "w1", "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}

	policy := DeriveKernelPolicy(
		fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined},
		TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen})

	rule, ok, found := workDirWriteRule(t, policy, work)
	if !ok {
		if found {
			t.Fatalf("working folder %q rule is read-only; want exactly read+write — the turn's own "+
				"working folder inside the data folder must not lose its write right like an operator path", work)
		}
		t.Fatalf("working folder %q has no rule at all; want one read+write rule", work)
	}
	if rule.Access != AccessRead|AccessWrite {
		t.Fatalf("working folder rule access = %s, want exactly read+write", accessString(rule.Access))
	}
	assertNoWriteWiderThanWorkDir(t, policy, work, home)
	// The grant is for THIS turn's folder only: a sibling workspace stays
	// without its own write rule.
	assertNoWriteAt(t, policy, filepath.Join(home, "workspaces", "w2", "work"))
}

// A data folder that is itself a symlink to another location: the working
// folder underneath it still gets its read+write rule — containment is decided
// on the real locations. Fails before the fix: the declared spelling passes
// through the operator path list and is stripped.
func TestDeriveKernelPolicy_SymlinkedDataFolderGrantsWorkDirReadWrite(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(base, "restricted-prefix")
	if err := os.Mkdir(prefix, 0o700); err != nil {
		t.Fatal(err)
	}
	appendRestrictedPrefix(t, prefix)

	realData := filepath.Join(prefix, "data-real")
	link := filepath.Join(prefix, "data-link")
	if err := os.Mkdir(realData, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realData, link); err != nil {
		t.Fatal(err)
	}
	workReal := filepath.Join(realData, "workspaces", "w1", "work")
	if err := os.MkdirAll(workReal, 0o700); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(link, "workspaces", "w1", "work")

	policy := DeriveKernelPolicy(
		fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined},
		TurnPolicyInput{HomePath: link, Model: FilesystemModelOpen})

	rule, ok, found := workDirWriteRule(t, policy, work)
	if !ok {
		if found {
			t.Fatalf("working folder %q (data folder %q is a symlink to %q) is read-only; want "+
				"read+write — containment must be decided on the real locations", work, link, realData)
		}
		t.Fatalf("working folder %q has no rule at all; want one read+write rule", work)
	}
	if rule.Access != AccessRead|AccessWrite {
		t.Fatalf("working folder rule access = %s, want exactly read+write", accessString(rule.Access))
	}
	assertNoWriteWiderThanWorkDir(t, policy, work, link)
}

// A working folder that is a symlink pointing OUT of the data folder gets no
// write right: containment on the real locations fails, so today's behaviour
// (operator-path treatment) stays.
func TestDeriveKernelPolicy_WorkDirSymlinkedOutOfDataFolderStaysReadOnly(t *testing.T) {
	prefix, home := restrictedPrefixFixture(t)
	outside := filepath.Join(prefix, "outside-target")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	agentDir := filepath.Join(home, "agents", "self")
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(agentDir, "work")
	if err := os.Symlink(outside, work); err != nil {
		t.Fatal(err)
	}

	policy := DeriveKernelPolicy(
		fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined},
		TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen})

	assertNoWriteAt(t, policy, work)
	assertNoWriteAt(t, policy, outside)
}

// A working folder under the restricted prefix but outside the data folder
// keeps today's behaviour: no write right.
func TestDeriveKernelPolicy_WorkDirUnderRestrictedPrefixOutsideDataFolderStaysReadOnly(t *testing.T) {
	prefix, home := restrictedPrefixFixture(t)
	work := filepath.Join(prefix, "elsewhere", "agents", "self", "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}

	policy := DeriveKernelPolicy(
		fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined},
		TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen})

	assertNoWriteAt(t, policy, work)
}

// An operator-added path under the restricted prefix keeps today's behaviour:
// write stripped, read preserved (the operator list is exactly what the
// restricted list guards).
func TestDeriveKernelPolicy_OperatorPathUnderRestrictedPrefixStaysReadOnly(t *testing.T) {
	prefix, home := restrictedPrefixFixture(t)
	ops := filepath.Join(prefix, "ops")
	if err := os.Mkdir(ops, 0o700); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(home, "workspaces", "w1", "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}

	policy := DeriveKernelPolicy(
		fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined},
		TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen, AllowedPaths: []string{ops}})

	rule, ok := granted(policy, ops)
	if !ok {
		t.Fatalf("operator path %q lost its rule entirely; want a read-only rule", ops)
	}
	if rule.Access != AccessRead {
		t.Fatalf("operator path rule access = %s, want exactly read (write stripped, read preserved)",
			accessString(rule.Access))
	}
}

// A shared (mount) folder under the restricted prefix keeps today's behaviour:
// no write right.
func TestDeriveKernelPolicy_SharedFolderUnderRestrictedPrefixStaysReadOnly(t *testing.T) {
	prefix, home := restrictedPrefixFixture(t)
	shared := filepath.Join(prefix, "shared-mount")
	if err := os.Mkdir(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(home, "workspaces", "w1", "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}

	policy := DeriveKernelPolicy(
		fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined, AllowedRoots: []string{shared}},
		TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen})

	rule, ok := granted(policy, shared)
	if !ok {
		t.Fatalf("shared folder %q lost its rule entirely; want a read-only rule", shared)
	}
	if rule.Access&AccessWrite != 0 {
		t.Fatalf("shared folder rule access = %s; write must stay stripped under the restricted prefix",
			accessString(rule.Access))
	}
}

// A folder whose name only STARTS like the data folder's name is a different
// folder: a working folder there keeps today's behaviour (no write), and the
// data folder's identity is not decided by a name prefix.
func TestDeriveKernelPolicy_NamePrefixSiblingOfDataFolderStaysReadOnly(t *testing.T) {
	prefix, home := restrictedPrefixFixture(t)
	if filepath.Base(home) != "data" {
		t.Fatalf("fixture: data folder basename = %q, want data", filepath.Base(home))
	}
	work := filepath.Join(prefix, "data-other", "agents", "self", "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}

	policy := DeriveKernelPolicy(
		fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined},
		TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen})

	assertNoWriteAt(t, policy, work)
}

// A data folder outside every restricted prefix is unchanged by the whole
// restricted-workdir behaviour: exactly one read+write rule at the declared
// working-folder spelling, no second rule at the symlink-resolved spelling,
// and an operator path inside the data folder keeps its read+write grant.
func TestDeriveKernelPolicy_UnrestrictedDataFolderKeepsSingleWorkDirRule(t *testing.T) {
	home, _ := unrestrictedDataFixture(t)
	work := filepath.Join(home, "workspaces", "w1", "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(home, "notes")
	if err := os.Mkdir(notes, 0o700); err != nil {
		t.Fatal(err)
	}

	policy := DeriveKernelPolicy(
		fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined},
		TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen, AllowedPaths: []string{notes}})

	var workRules []PathRule
	for _, r := range policy.FilesystemRules {
		if filepath.Clean(r.Path) == filepath.Clean(work) {
			workRules = append(workRules, r)
		}
	}
	if len(workRules) != 1 {
		t.Fatalf("working folder emitted %d rules, want exactly 1", len(workRules))
	}
	if workRules[0].Access != AccessRead|AccessWrite {
		t.Fatalf("working folder rule access = %s, want exactly read+write", accessString(workRules[0].Access))
	}
	resolvedWork, err := filepath.EvalSymlinks(work)
	if err != nil {
		t.Fatal(err)
	}
	if resolvedWork != work {
		assertNoWriteAt(t, policy, resolvedWork)
	}
	notesRule, ok := granted(policy, notes)
	if !ok || notesRule.Access != AccessRead|AccessWrite {
		got := "missing"
		if ok {
			got = accessString(notesRule.Access)
		}
		t.Fatalf("operator path inside an unrestricted data folder: access = %s, want exactly read+write", got)
	}
}

// A working folder whose containment cannot be decided (its path cannot be
// resolved through symlinks because intermediate folders do not exist) keeps
// today's behaviour: read-only through the operator path list.
func TestDeriveKernelPolicy_UnresolvableWorkDirKeepsReadOnly(t *testing.T) {
	_, home := restrictedPrefixFixture(t)
	work := filepath.Join(home, "agents", "self", "work") // agents/ deliberately not created
	if _, err := os.Stat(work); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fixture: %q must not exist for this case", work)
	}

	// The fallback to read-only must not be silent: one warning carries the
	// working folder, the data folder and the resolution error itself.
	var logBuf bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	defer slog.SetDefault(previousLogger)

	policy := DeriveKernelPolicy(
		fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined},
		TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen})

	warning := logBuf.String()
	if !strings.Contains(warning, work) || !strings.Contains(warning, home) ||
		!strings.Contains(warning, "no such file or directory") {
		t.Fatalf("Fails before the fix: the unresolvable working folder produced no warning with both paths and the reason; log:\n%s", warning)
	}

	rule, ok := granted(policy, work)
	if !ok {
		t.Fatalf("working folder %q lost its rule entirely; want today's read-only rule", work)
	}
	if rule.Access != AccessRead {
		t.Fatalf("unresolvable working folder rule access = %s, want exactly read (today's behaviour)",
			accessString(rule.Access))
	}
}

// With the working-folder grant in force inside a restricted data folder, the
// protection inside the data folder is unchanged: config, keys and other
// agents' trees stay denied at the kernel layer.
func TestDeriveKernelPolicy_RestrictedWorkDirGrantKeepsSecretsAndOtherAgentsDenied(t *testing.T) {
	_, home := restrictedPrefixFixture(t)
	work := filepath.Join(home, "workspaces", "w1", "work")
	// The sibling workspace is created on disk: the deny enumeration is
	// walk-based and can only name entries that exist.
	if err := os.MkdirAll(filepath.Join(home, "workspaces", "w2"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}

	policy := DeriveKernelPolicy(
		fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined},
		TurnPolicyInput{HomePath: home, Model: FilesystemModelOpen})

	for _, secret := range []string{"config.json", "master.key", "credentials.json"} {
		if !denied(policy, filepath.Join(home, secret)) {
			t.Errorf("%s must stay denied while the working folder is granted", secret)
		}
	}
	if !denied(policy, filepath.Join(home, "agents")) {
		t.Error("other agents' tree (agents/) must stay denied while the working folder is granted")
	}
	if !denied(policy, filepath.Join(home, "workspaces", "w2")) {
		t.Error("another workspace must stay denied while the working folder is granted")
	}
}

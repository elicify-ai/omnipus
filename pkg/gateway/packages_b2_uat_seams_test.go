package gateway

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// DB2-24 and FR-055 (spec "Fault build"): the fault seams are switched on only by
// two start-up environment variables, and only in a build tagged
// omnipus_uat_seams; the normal build ignores them. The variables are read once
// at process start, so a test cannot show "ignored" by setting them in its own
// process: package initialisation has already run. The proof therefore starts a
// fresh process (this test binary) with the variables in its environment and
// checks, inside that process, whether any seam is switched on. The check is the
// whole packageT5 struct against its zero value, so a seam field the implementer
// adds later is covered without anyone updating a hand-written list (the landed
// packageSeamsBlocked names its fields one by one).
//
// The tests that use this file:
//
//	TestB2UATSeamsAbsentFromDefaultBuild    default build only; a guard that passes
//	                                        on the unchanged release
//	TestB2UATSeamsChildAssertionIsLive      default build only; instrument control
//	TestB2UATSeamsHonourEnvInFaultBuild     fault build only; its positive control,
//	                                        which fails on the unchanged release
//
// The fault-build file compiles only with the tag, as the spec's mechanism
// requires, so it never runs in a default run. Run it with
// `go test -tags goolm,stdjson,omnipus_uat_seams -run '^TestB2UATSeams' ./pkg/gateway/`
// and count the named result lines (test-disputes.md D32).

// b2SeamSteps are the step names revision 7 names for the two variables.
var b2SeamSteps = []string{"publish", "discard_folder_remove", "team_leave"}

const (
	b2SeamChildEnv  = "B2_UAT_SEAMS_CHILD"
	b2SeamExpectEnv = "B2_UAT_SEAMS_EXPECT"
	b2SeamFailEnv   = "OMNIPUS_UAT_PACKAGE_FAIL"
	b2SeamPauseEnv  = "OMNIPUS_UAT_PACKAGE_PAUSE"
)

// b2RunSeamChild starts this test binary as a fresh process that runs only
// TestB2UATSeamsHelperProcess. failValue and pauseValue are the values of the two
// variables for the child (empty means the variable is not set for it); expect is
// "on" or "off", what the child must find. It returns the child's combined output
// and its exit error (nil on exit 0).
func b2RunSeamChild(t *testing.T, failValue, pauseValue, expect string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestB2UATSeamsHelperProcess$", "-test.v", "-test.count=1")
	env := append([]string(nil), os.Environ()...)
	env = append(env, b2SeamChildEnv+"=1", b2SeamExpectEnv+"="+expect)
	if failValue != "" {
		env = append(env, b2SeamFailEnv+"="+failValue)
	}
	if pauseValue != "" {
		env = append(env, b2SeamPauseEnv+"="+pauseValue)
	}
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestB2UATSeamsHelperProcess is the child. Started by go test it does nothing,
// which is the standard helper-process idiom; the parent starts it with the marker
// set and requires the marker line it prints, so a child that did nothing cannot
// satisfy a parent.
func TestB2UATSeamsHelperProcess(t *testing.T) {
	if os.Getenv(b2SeamChildEnv) != "1" {
		return
	}
	fail, pause := os.Getenv(b2SeamFailEnv), os.Getenv(b2SeamPauseEnv)
	switchedOn := !reflect.ValueOf(packageT5).IsZero()
	fmt.Printf("B2_UAT_CHILD fail=%s pause=%s switched_on=%t\n", fail, pause, switchedOn)
	require.Equal(t, os.Getenv(b2SeamExpectEnv) == "on", switchedOn,
		"a package seam is switched on at start (packageT5 differs from its zero value) when the fault variables are set: expected %q", os.Getenv(b2SeamExpectEnv))
}

// Instrument control, both builds: the zero-value check sees every kind of seam
// field, so "the whole struct is zero" in the child cannot be vacuous.
func TestB2UATSeamsPredicateSeesEverySeamKind(t *testing.T) {
	saved := packageT5
	t.Cleanup(func() { packageT5 = saved })
	packageT5 = packageT5Seams{}
	require.True(t, reflect.ValueOf(packageT5).IsZero(), "an empty seam set is the zero value")

	for _, set := range []struct {
		name  string
		apply func()
	}{
		{"func_field", func() { packageT5.AuditWrite = func(string, map[string]string) error { return nil } }},
		{"string_field", func() { packageT5.CrashAt = "E1" }},
		{"bool_field", func() { packageT5.ReloadTimeout = true }},
	} {
		packageT5 = packageT5Seams{}
		set.apply()
		require.False(t, reflect.ValueOf(packageT5).IsZero(), "a %s that is switched on makes the struct differ from its zero value", set.name)
	}
}

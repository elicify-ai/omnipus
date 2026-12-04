//go:build !omnipus_uat_seams

package gateway

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// DB2-24, FR-055 and spec "Fault build" (spec lines 1803, 2032 and 2218): the
// default build ignores the two fault variables. Class: guard. It passes on the
// unchanged release (nothing reads the variables) and means something only next
// to its positive control, TestB2UATSeamsHonourEnvInFaultBuild, which fails on
// the unchanged release when built with the tag. A mutation that reads the
// variables in the default build (a seam switched on from the environment, in a
// file without the build tag) must make this test fail.
func TestB2UATSeamsAbsentFromDefaultBuild(t *testing.T) {
	for _, step := range b2SeamSteps {
		t.Run(step, func(t *testing.T) {
			failValue, pauseValue := step+":1", step+":1:3600"
			out, err := b2RunSeamChild(t, failValue, pauseValue, "off")
			require.NoError(t, err, "DB2-24: a default-build process started with %s=%s and %s=%s has a seam switched on; child output:\n%s", b2SeamFailEnv, failValue, b2SeamPauseEnv, pauseValue, out)
			require.Contains(t, out, "B2_UAT_CHILD fail="+failValue+" pause="+pauseValue+" switched_on=false", "the child really started with both variables and found no seam")
			require.Contains(t, out, "--- PASS: TestB2UATSeamsHelperProcess", "the child's own test ran and passed")
		})
	}
}

// Instrument control: the child's assertion can fail. A child that always passed
// would let the guard above pass for any build. Here the child expects a switched
// on seam, which the default build does not have, so it must exit with a failure
// that names the cause.
func TestB2UATSeamsChildAssertionIsLive(t *testing.T) {
	out, err := b2RunSeamChild(t, "publish:1", "publish:1:3600", "on")
	require.Error(t, err, "a child that expects a switched-on seam must fail in the default build; output:\n%s", out)
	require.Contains(t, out, "switched_on=false", "the child reports what it found")
	require.Contains(t, out, "--- FAIL: TestB2UATSeamsHelperProcess", "the failure comes from the child's assertion")
}

//go:build s1seams

package tools

import "github.com/elicify-ai/omnipus/pkg/testseam"

// The fixture of the failed write with a failed cleanup (#2310 N4) is the
// new-file gate of the test build.
func init() { installPictureNewFileFailure = testseam.SetNewFileFailure }

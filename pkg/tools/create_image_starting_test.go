package tools

import (
	"bytes"
	"fmt"
	"image/jpeg"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers/images"
)

// FR-19, S-46, Starting pictures #1: supported, unknown and create-only are
// different. Inputs retain their bytes, MIME and order regardless of names.
func TestA1CreateImageSendsExactlyAllowedStartingPicturesInOrder(t *testing.T) {
	yes, no := true, false
	for _, tc := range []struct {
		name      string
		canChange *bool
		count     int
		omit      bool
	}{
		{"create only with no starting pictures", &no, 0, true},
		{"explicit empty list", &no, 0, false},
		{"not checked", nil, 1, false},
		{"known can change", &yes, 4, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := a1NewRig(t)
			a.canChange = tc.canChange
			args := a.args()
			entries := []images.Input{{Data: a1PNG(t, 2, 1), MIMEType: "image/png"}, {Data: a1JPEG(t, 3, 2), MIMEType: "image/jpeg"}, {Data: a1WebP(t), MIMEType: "image/webp"}, {Data: a1PNG(t, 1, 2), MIMEType: "image/png"}}[:tc.count]
			if !tc.omit {
				args["images"] = a1PutStarts(t, a.workDir(), entries...)
			}
			a.success(a.run(args), "images/red-boat.png", "", "Saved as images/red-boat.png.")
			a.request(a1WantRequest("square", "medium", entries...))
			if tc.count > 0 && !reflect.DeepEqual(a.changeReads, [][2]string{{a1Provider, a1Model}}) {
				t.Fatalf("can-change lookup = %q, want once for the configured pair", a.changeReads)
			}
		})
	}
}

// FR-19, S-46, T-22: a failed later list load makes capability unknown on the
// same tool, so an earlier known create-only refusal cannot become sticky.
func TestA1CreateImageUsesUnknownCapabilityAfterLaterListFailure(t *testing.T) {
	a := a1NewRig(t)
	no := false
	a.canChange = &no
	in := images.Input{Data: a.output, MIMEType: "image/png"}
	args := a.args()
	args["images"] = a1PutStarts(t, a.workDir(), in)
	tool := NewCreateImageTool(a.deps)
	first := tool.Execute(a.ctx, args)
	a1Failure(t, first, "not_set_up", a1OnlyCreates, a1BeforeMessage("not_set_up"))
	a.noSend(0, 0)
	a.canChange = nil
	second := tool.Execute(WithToolCallID(a.ctx, "picture-call-after-list-failure"), args)
	a.success(second, "images/red-boat.png", "", "Saved as images/red-boat.png.")
	want := a1WantRequest("square", "medium", in)
	want.CallID = "picture-call-after-list-failure"
	if !reflect.DeepEqual(a.requests, []images.Request{want}) || a.built != 1 || a.creates != 1 || a.settingReads != 2 {
		t.Fatalf("after list failure: sent=%d, built=%d, Create=%d, reads=%d; want one exact new request and one setting read per invocation", len(a.requests), a.built, a.creates, a.settingReads)
	}
	if !reflect.DeepEqual(a.changeReads, [][2]string{{a1Provider, a1Model}, {a1Provider, a1Model}}) {
		t.Fatalf("capability must be read anew, got %v", a.changeReads)
	}
}

// FR-19, T-22, Starting pictures #3–6. Byte limits are binary MB, not
// rounded decimal estimates. Pad real images without changing their type.
func TestA1CreateImageEnforcesStartingPictureByteLimitsAndTypes(t *testing.T) {
	const mib = 1 << 20
	pngData := a1PNG(t, 1, 1)
	pad := func(n int) []byte { b := make([]byte, n); copy(b, pngData); return b }
	for _, tc := range []struct {
		name   string
		sizes  []int
		input  []byte
		reason string
	}{
		{"each byte under", []int{20*mib - 1}, nil, ""},
		{"each exact", []int{20 * mib}, nil, ""},
		{"each one byte over", []int{20*mib + 1}, nil, "I can't use the starting picture: it is larger than 20 MB."},
		{"total one byte under", []int{20 * mib, 20*mib - 1}, nil, ""},
		{"total exact", []int{20 * mib, 20 * mib}, nil, ""},
		{"total one byte over", []int{20 * mib, 20*mib - 1024, 1025}, nil, a1Total},
		{"gif", nil, a1GIF(t), a1BadType},
		{"pdf", nil, []byte("%PDF-1.7\n"), a1BadType},
		{"text named png", nil, []byte("this is not a picture"), a1BadType},
		{"empty", nil, []byte{}, a1BadType},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := a1NewRig(t)
			args := a.args()
			var entries []images.Input
			if tc.input != nil {
				a1Write(t, filepath.Join(a.workDir(), "starting.png"), tc.input)
				args["images"] = []any{"starting.png"}
			}
			if len(tc.sizes) > 0 {
				entries = make([]images.Input, len(tc.sizes))
				for i, n := range tc.sizes {
					entries[i] = images.Input{Data: pad(n), MIMEType: "image/png"}
				}
				args["images"] = a1PutStarts(t, a.workDir(), entries...)
			}
			res := a.run(args)
			if tc.reason != "" {
				a1Failure(t, res, "other", tc.reason, a1Before)
				a.noSend(0, 0)
				a.noSavedFile()
				return
			}
			a.success(res, "images/red-boat.png", "", "Saved as images/red-boat.png.")
			a.request(a1WantRequest("square", "medium", entries...))
		})
	}
}

// FR-19: a real 48-megapixel JPEG is under the configured byte
// limit and must reach the caller byte-for-byte; the output cap is not an input cap.
func TestA1CreateImageSendsA48MegapixelStartingPhotoUnchanged(t *testing.T) {
	const width, height = 8000, 6000
	a := a1NewRig(t)
	photo := a1JPEG(t, width, height)
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(photo))
	if err != nil || cfg.Width != width || cfg.Height != height || int64(len(photo)) >= a.deps.MaxPictureBytes {
		t.Fatalf("fixture not a 48 megapixel photo under byte limit: %d×%d, %d bytes, %v", cfg.Width, cfg.Height, len(photo), err)
	}
	args := a.args()
	in := images.Input{Data: photo, MIMEType: "image/jpeg"}
	args["images"] = a1PutStarts(t, a.workDir(), in)
	a.success(a.run(args), "images/red-boat.png", "", "Saved as images/red-boat.png.")
	a.request(a1WantRequest("square", "medium", in))
}

// FR-19: header type and byte limits apply to an input, not a
// pixel decode. The same bytes must still be rejected if returned as output.
func TestA1CreateImageDoesNotDecodeStartingPicturePixels(t *testing.T) {
	full := a1PNG(t, 17, 13)
	cut := full[:len(full)-1]
	t.Run("still sent as a start", func(t *testing.T) {
		a := a1NewRig(t)
		args := a.args()
		in := images.Input{Data: cut, MIMEType: "image/png"}
		args["images"] = a1PutStarts(t, a.workDir(), in)
		a.success(a.run(args), "images/red-boat.png", "", "Saved as images/red-boat.png.")
		a.request(a1WantRequest("square", "medium", in))
	})
	t.Run(fmt.Sprintf("refused as a %d-byte answer", len(cut)), func(t *testing.T) {
		a := a1NewRig(t)
		a.output = cut
		a1Failure(t, a.run(a.args()), "other", a1NotUsable, a1After)
		a.request(a1WantRequest("square", "medium"))
		a.noSavedFile()
		if len(a.records) != 0 {
			t.Fatal("undecodable answer was counted")
		}
	})
}

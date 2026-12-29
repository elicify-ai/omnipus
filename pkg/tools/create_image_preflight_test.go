package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
)

const (
	a1NoModel     = "I can't make pictures yet: no image model is chosen."
	a1Removed     = "I can't make pictures with OpenRouter: it is no longer connected."
	a1SignedOut   = "OpenRouter is signed out in Omnipus, so no picture was made. Sign in or enter the key again."
	a1OwnAddress  = "I can't make pictures with OpenRouter: it uses its own address, and pictures only work with the original one."
	a1OnlyCreates = "picture-model-fixture can only create pictures, not change them. Choose another image model."
	a1Many        = "I can't use the starting pictures: at most 4 are possible."
	a1Total       = "I can't use the starting pictures: together they are larger than 40 MB."
	a1Open        = "I can't use the starting picture: the file can't be opened."
	a1BadType     = "I can't use the starting picture: it is not a PNG, JPEG or WebP picture."
	a1Folder      = "I can't save files in this folder, so I didn't ask for a picture. Check that the folder can be written to."
	a1NotReached  = "I can't reach OpenRouter, so no picture was made. Check your network or proxy."
	a1NotUsable   = "OpenRouter did not send a usable picture. It may have been charged, so I didn't try again."
	a1NotSaved    = "The picture was made and may be charged, but I couldn't save it."
)

func a1Failure(t *testing.T, res *ToolResult, kind, reason, instruction string) {
	t.Helper()
	var failure *ImageFailure
	if !res.IsError || !errors.As(res.Err, &failure) || res.CreatedPicture != nil || len(res.Media) != 0 {
		t.Fatalf("want typed image failure, no created picture or media; IsError=%t Err=%v Picture=%v Media=%v", res.IsError, res.Err, res.CreatedPicture, res.Media)
	}
	if string(failure.Kind) != kind || failure.Reason != reason || failure.Message != instruction || failure.Error() != reason {
		t.Fatalf("failure kind/reason/message = %q / %q / %q; want %q / %q / %q", failure.Kind, failure.Reason, failure.Message, kind, reason, instruction)
	}
	var got generated.ImageFailed
	if err := json.Unmarshal([]byte(res.ForLLM), &got); err != nil {
		t.Fatalf("agent failure is not ImageFailed JSON: %v", err)
	}
	want := generated.ImageFailed{Error: "image_failed", Kind: kind, Reason: reason, Message: instruction, Tool: "create_image"}
	if got != want {
		t.Fatalf("agent failure = %+v, want %+v", got, want)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(res.ForLLM), &fields); err != nil || len(fields) != 5 {
		t.Fatalf("agent failure must have exactly the five contract fields: %v; keys=%d", err, len(fields))
	}
}

func a1BeforeMessage(kind string) string {
	if kind == "not_set_up" {
		return a1Before + " Settings, Providers, Image model."
	}
	return a1Before
}

func (a *a1Rig) noSend(wantBuilding, wantCreate int) {
	a.t.Helper()
	if len(a.requests) != 0 || len(a.records) != 0 || a.built != wantBuilding || a.creates != wantCreate {
		a.t.Fatalf("built=%d Create=%d sent=%d accounted=%d, want %d/%d/0/0", a.built, a.creates, len(a.requests), len(a.records), wantBuilding, wantCreate)
	}
}

func a1OrdinaryRefusal(t *testing.T, res *ToolResult) {
	t.Helper()
	var typed *ImageFailure
	if !res.IsError || res.ForLLM == "" || errors.As(res.Err, &typed) || res.CreatedPicture != nil || len(res.Media) != 0 {
		t.Fatalf("want an ordinary error without picture or media, got IsError=%t Err=%v Text=%q", res.IsError, res.Err, res.ForLLM)
	}
}

// FR-01, FR-19, T-22, Names #5–6: invalid arguments are ordinary refusals.
func TestA1CreateImageRefusesBadParametersBeforeReadingSettings(t *testing.T) {
	cases := []struct {
		field string
		value any
	}{
		{"prompt", nil}, {"prompt", " \t\n"}, {"prompt", 3},
		{"shape", "round"}, {"shape", 3}, {"quality", "ultra"}, {"quality", 3},
		{"name", 3}, {"images", "one.jpg"}, {"images", []any{3}},
		{"name", "../boat.png"}, {"name", "a/b.png"}, {"name", `a\b.png`},
		{"name", "/tmp/b.png"}, {"name", "CON.png"}, {"name", "boat?.png"},
		{"name", "boat ."}, {"name", "boat "}, {"name", ".png"}, {"name", ".."},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s=%v", tc.field, tc.value), func(t *testing.T) {
			a := a1NewRig(t)
			args := a.args()
			args[tc.field] = tc.value
			if tc.value == nil {
				delete(args, tc.field)
			}
			a1OrdinaryRefusal(t, a.run(args))
			a.noSend(0, 0)
			a.noSavedFile()
			if a.settingReads != 0 {
				t.Fatalf("invalid parameters still read setting %d times", a.settingReads)
			}
		})
	}
}

type a1PreflightCase struct {
	name, kind, reason string
	apply              func(*a1Rig, map[string]any)
}

func a1PutValidStart(a *a1Rig, args map[string]any) {
	args["images"] = a1PutStarts(a.t, a.workDir(), images.Input{Data: a.output})
}

func a1Five(args map[string]any) {
	args["images"] = []any{"starting-1.txt", "starting-1.txt", "starting-1.txt", "starting-1.txt", "starting-1.txt"}
}

func a1BlockedFolder(a *a1Rig, _ map[string]any) {
	a1Write(a.t, a.outputDir(), []byte("not a directory"))
}

// FR-16, FR-19, Error lines: each refusal independently stops before Create.
func TestA1CreateImagePreflightRefusalsNeverSend(t *testing.T) {
	for _, tc := range []a1PreflightCase{
		{"nil setting", "not_set_up", a1NoModel, func(a *a1Rig, _ map[string]any) { a.choice = nil }},
		{"empty setting", "not_set_up", a1NoModel, func(a *a1Rig, _ map[string]any) { a.choice = &config.ImageCreationModel{} }},
		{"half setting", "not_set_up", a1NoModel, func(a *a1Rig, _ map[string]any) { a.choice.Model = " " }},
		{"removed", "not_set_up", a1Removed, func(a *a1Rig, _ map[string]any) {
			a.facts = func() images.ProviderFacts { return images.ProviderFacts{Connected: true} }
		}},
		{"unoffered connection", "not_set_up", "I can't make pictures with fixture-unoffered: it doesn't offer image models.", func(a *a1Rig, _ map[string]any) { a.choice.Provider = "fixture-unoffered" }},
		{"signed out", "sign_in_again", a1SignedOut, func(a *a1Rig, _ map[string]any) {
			a.facts = func() images.ProviderFacts { return images.ProviderFacts{Configured: true} }
		}},
		{"own address", "not_set_up", a1OwnAddress, func(a *a1Rig, _ map[string]any) {
			a.facts = func() images.ProviderFacts {
				return images.ProviderFacts{Configured: true, Connected: true, OwnAddress: true}
			}
		}},
		{"create only", "not_set_up", a1OnlyCreates, func(a *a1Rig, args map[string]any) { no := false; a.canChange = &no; a1PutValidStart(a, args) }},
		{"five starts", "other", a1Many, func(a *a1Rig, args map[string]any) { a1PutValidStart(a, args); a1Five(args) }},
		{"missing file", "other", a1Open, func(_ *a1Rig, args map[string]any) { args["images"] = []any{"private-start.png"} }},
		{"folder as input", "other", a1Open, func(a *a1Rig, args map[string]any) { args["images"] = []any{"."} }},
		{"second file missing", "other", "I can't use starting picture 2: the file can't be opened.", func(a *a1Rig, args map[string]any) {
			a1PutValidStart(a, args)
			args["images"] = []any{"starting-1.txt", "private-start.png"}
		}},
		{"blocked output folder", "other", a1Folder, a1BlockedFolder},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := a1NewRig(t)
			args := a.args()
			tc.apply(a, args)
			res := a.run(args)
			a1Failure(t, res, tc.kind, tc.reason, a1BeforeMessage(tc.kind))
			a.noSend(0, 0)
			if tc.name == "blocked output folder" {
				a1File(t, a.outputDir(), []byte("not a directory"))
			} else {
				a.noSavedFile()
			}
		})
	}
}

// FR-19, T-22: with two independent causes, the first must win.
func TestA1CreateImagePreflightChoosesEarlierOfTwoFailures(t *testing.T) {
	// The three provider facts use false for removal/disconnection and true for
	// an own address. Enabling only the named causes avoids a hidden third one.
	for _, tc := range []struct {
		name, kind, reason string
		apply              func(*a1Rig, map[string]any)
	}{
		{"invalid params before model", "", "", func(a *a1Rig, args map[string]any) { args["shape"] = "round"; a.choice = nil }},
		{"no model before removed", "not_set_up", a1NoModel, func(a *a1Rig, _ map[string]any) {
			a.choice = nil
			a.facts = func() images.ProviderFacts { return images.ProviderFacts{Connected: true} }
		}},
		{"removed before signed out", "not_set_up", a1Removed, func(a *a1Rig, _ map[string]any) {
			a.facts = func() images.ProviderFacts { return images.ProviderFacts{} }
		}},
		{"removed before own address", "not_set_up", a1Removed, func(a *a1Rig, _ map[string]any) {
			a.facts = func() images.ProviderFacts { return images.ProviderFacts{Connected: true, OwnAddress: true} }
		}},
		{"signed out before own address", "sign_in_again", a1SignedOut, func(a *a1Rig, _ map[string]any) {
			a.facts = func() images.ProviderFacts { return images.ProviderFacts{Configured: true, OwnAddress: true} }
		}},
		{"own address before create only", "not_set_up", a1OwnAddress, func(a *a1Rig, args map[string]any) {
			a.facts = func() images.ProviderFacts {
				return images.ProviderFacts{Configured: true, Connected: true, OwnAddress: true}
			}
			no := false
			a.canChange = &no
			a1PutValidStart(a, args)
		}},
		{"create only before count", "not_set_up", a1OnlyCreates, func(a *a1Rig, args map[string]any) {
			no := false
			a.canChange = &no
			a1PutValidStart(a, args)
			a1Five(args)
		}},
		{"count before missing file", "other", a1Many, func(_ *a1Rig, args map[string]any) { a1Five(args) }},
		{"second file missing before content of first", "other", "I can't use starting picture 2: the file can't be opened.", func(a *a1Rig, args map[string]any) {
			a1Write(a.t, filepath.Join(a.workDir(), "bad.png"), []byte("not PNG"))
			args["images"] = []any{"bad.png", "missing.png"}
		}},
		{"byte limit before file type", "other", "I can't use the starting picture: it is larger than 1 MB.", func(a *a1Rig, args map[string]any) {
			a.deps.MaxPictureBytes = 1 << 20
			args["images"] = a1PutStarts(a.t, a.workDir(), images.Input{Data: make([]byte, (1<<20)+1)})
		}},
		{"total before content", "other", a1Total, func(a *a1Rig, args map[string]any) {
			p := make([]byte, (20<<20)/2)
			last := make([]byte, len(p)+1)
			args["images"] = a1PutStarts(a.t, a.workDir(), images.Input{Data: p}, images.Input{Data: p}, images.Input{Data: p}, images.Input{Data: last})
		}},
		{"invalid content before output folder", "other", a1BadType, func(a *a1Rig, args map[string]any) {
			args["images"] = a1PutStarts(a.t, a.workDir(), images.Input{Data: []byte("not PNG")})
			a1BlockedFolder(a, args)
		}},
		{"folder before connection", "other", a1Folder, func(a *a1Rig, args map[string]any) {
			a1BlockedFolder(a, args)
			a.buildErr = errors.New("fixture should not be reached")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := a1NewRig(t)
			args := a.args()
			tc.apply(a, args)
			res := a.run(args)
			if tc.kind == "" {
				a1OrdinaryRefusal(t, res)
			} else {
				a1Failure(t, res, tc.kind, tc.reason, a1BeforeMessage(tc.kind))
			}
			a.noSend(0, 0)
		})
	}
}

// FR-16, T-18: the second facts read can refuse before the stand-in sends.
func TestA1CreateImageRechecksFactsJustBeforeSending(t *testing.T) {
	for _, tc := range []struct {
		name, kind, reason string
		final              images.ProviderFacts
	}{
		{"removed", "not_set_up", a1Removed, images.ProviderFacts{Connected: true}},
		{"signed out", "sign_in_again", a1SignedOut, images.ProviderFacts{Configured: true}},
		{"own address", "not_set_up", a1OwnAddress, images.ProviderFacts{Configured: true, Connected: true, OwnAddress: true}},
		{"still ready", "", "", a1Ready()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := a1NewRig(t)
			a.facts = func() images.ProviderFacts {
				if a.creates == 0 {
					return a1Ready()
				}
				return tc.final
			}
			res := a.run(a.args())
			if !reflect.DeepEqual(a.factReads, []string{a1Provider, a1Provider}) {
				t.Fatalf("facts reads = %v, want the selected provider twice", a.factReads)
			}
			if tc.kind == "" {
				a.success(res, "images/red-boat.png", "", "Saved as images/red-boat.png.")
				a.request(a1WantRequest("square", "medium"))
				return
			}
			a1Failure(t, res, tc.kind, tc.reason, a1BeforeMessage(tc.kind))
			a.noSend(1, 1)
			a.noSavedFile()
		})
	}
}

func a1Permission(t *testing.T, res *ToolResult, wantCode string) {
	t.Helper()
	var denied generated.PermissionDenied
	err := json.Unmarshal([]byte(res.ForLLM), &denied)
	code := ""
	if denied.Code != nil {
		code = *denied.Code
	}
	if !res.IsError || err != nil || denied.Error != "permission_denied" || denied.Tool != "create_image" || !denied.Permanent || code != wantCode || res.CreatedPicture != nil || len(res.Media) != 0 {
		t.Fatalf("want permanent create_image permission_denied (%q) without picture or media; got %q (%v)", wantCode, res.ForLLM, err)
	}
}

func a1RelativeStartLink(t *testing.T, target, link string) {
	t.Helper()
	relative, err := filepath.Rel(filepath.Dir(link), target)
	if err != nil {
		t.Fatal(err)
	}
	if linkErr := os.Symlink(relative, link); linkErr != nil {
		t.Fatal(linkErr)
	}
}

// FR-19, Starting pictures #7: a real image in a protected
// fixture is refused under the unrestricted posture, by direct path and link.
func TestA1CreateImageNeverSendsProtectedStartingPictures(t *testing.T) {
	for _, route := range []string{"plain", "link", "allowed link control", "absolute link to allowed file", "outside confined"} {
		t.Run(route, func(t *testing.T) {
			a := a1NewRig(t)
			args := a.args()
			imagePath := filepath.Join(a.layout.Home, "master.key")
			code := "protected_internal_file"
			switch route {
			case "allowed link control", "absolute link to allowed file":
				imagePath = filepath.Join(a.workDir(), "allowed.png")
			case "outside confined":
				imagePath = filepath.Join(a.layout.Outside, "not-in-work.png")
				a.ctx = WithReadConfined(a.ctx, true)
				code = ""
			}
			a1Write(t, imagePath, a.output)
			arg := imagePath
			switch route {
			case "link", "allowed link control":
				arg = "starting-link.png"
				a1RelativeStartLink(t, imagePath, filepath.Join(a.workDir(), arg))
			case "absolute link to allowed file":
				arg = "starting-link.png"
				if err := os.Symlink(imagePath, filepath.Join(a.workDir(), arg)); err != nil {
					t.Fatal(err)
				}
			}
			args["images"] = []any{arg}
			res := a.run(args)
			if route == "allowed link control" {
				a.success(res, "images/red-boat.png", "", "Saved as images/red-boat.png.")
				a.request(a1WantRequest("square", "medium", images.Input{Data: a.output, MIMEType: "image/png"}))
				return
			}
			if route == "absolute link to allowed file" {
				a1Failure(t, res, "other", a1Open, a1Before)
			} else {
				a1Permission(t, res, code)
			}
			a.noSend(0, 0)
			a.noSavedFile()
			a1File(t, imagePath, a.output)
		})
	}
}

// FR-19, T-22, Starting pictures #8: re-resolve and check the same file at
// read time. A newly forbidden target is a permission denial, not a bad picture.
func TestA1CreateImageRefusesStartingPictureChangedBetweenCheckAndRead(t *testing.T) {
	for _, route := range []string{"unchanged link control", "file exchanged", "link retargeted inside workspace", "link retargeted to protected fixture"} {
		t.Run(route, func(t *testing.T) {
			a := a1NewRig(t)
			original := filepath.Join(a.workDir(), "starting.png")
			alternate := filepath.Join(a.workDir(), "replacement.png")
			forbidden := route == "link retargeted to protected fixture"
			if forbidden {
				alternate = filepath.Join(a.layout.Home, "master.key")
			}
			// Create both targets before checking. Matching sizes and modification
			// times make file identity, not a metadata difference, decisive.
			a1Write(t, original, a.output)
			a1Write(t, alternate, a.output)
			originalInfo, err := os.Stat(original)
			if err != nil {
				t.Fatal(err)
			}
			stamp := originalInfo.ModTime()
			if timeErr := os.Chtimes(alternate, stamp, stamp); timeErr != nil {
				t.Fatal(timeErr)
			}
			alternateInfo, err := os.Stat(alternate)
			if err != nil {
				t.Fatal(err)
			}
			if os.SameFile(originalInfo, alternateInfo) || originalInfo.Size() != alternateInfo.Size() || !stamp.Equal(alternateInfo.ModTime()) {
				t.Fatal("fixture needs distinct files with the same size and modification time")
			}

			checkedPath := original
			if route != "file exchanged" {
				checkedPath = filepath.Join(a.workDir(), "starting-link.png")
				a1RelativeStartLink(t, original, checkedPath)
			}
			tool := NewCreateImageTool(a.deps)
			checked, refusal := tool.checkStartingPictures(a.ctx, []string{filepath.Base(checkedPath)})
			if refusal != nil || len(checked) != 1 {
				t.Fatalf("initial check must accept exactly one starting picture; got %d, refusal %v", len(checked), refusal)
			}

			switch route {
			case "file exchanged":
				if err := os.Rename(alternate, checkedPath); err != nil {
					t.Fatal(err)
				}
			case "link retargeted inside workspace", "link retargeted to protected fixture":
				replacementLink := filepath.Join(a.workDir(), "replacement-link.png")
				a1RelativeStartLink(t, alternate, replacementLink)
				if err := os.Rename(replacementLink, checkedPath); err != nil {
					t.Fatal(err)
				}
			}

			got, refusal := tool.readStartingPictures(a.ctx, checked)
			if route == "unchanged link control" {
				want := []images.Input{{Data: a.output, MIMEType: "image/png"}}
				if refusal != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("unchanged link: got %d inputs, refusal %v; want one PNG with the exact original bytes", len(got), refusal)
				}
				return
			}
			if got != nil || refusal == nil {
				t.Fatalf("changed path must return a refusal and nil inputs; got %d inputs, refusal %v", len(got), refusal)
			}
			if forbidden {
				a1Permission(t, refusal, "protected_internal_file")
			} else {
				a1Failure(t, refusal, "other", a1Open, a1Before)
			}
		})
	}
}

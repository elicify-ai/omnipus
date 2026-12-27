package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	fixture "github.com/elicify-ai/omnipus/tests/l1_red/protectedfixture"
)

const (
	a1Provider       = "openrouter"
	a1Model          = "picture-model-fixture"
	a1CallID         = "picture-call-a1"
	a1Prompt         = "A small red boat!"
	a1Before         = "No picture was requested. Tell the user what to do."
	a1After          = "The picture may already be charged. Do not try again unless the user asks."
	a1OutsideLibrary = "This folder is not in a Library, so the user can't open the picture there."
)

type a1CallerFunc func(context.Context, images.Request) (images.Result, error)

func (f a1CallerFunc) Create(ctx context.Context, r images.Request) (images.Result, error) {
	return f(ctx, r)
}

type a1Rig struct {
	t            *testing.T
	layout       fixture.Layout
	ctx          context.Context
	deps         CreateImageDeps
	choice       *config.ImageCreationModel
	facts        func() images.ProviderFacts
	canChange    *bool
	buildErr     error
	reply        func(context.Context) (images.Result, error)
	onRecord     func(context.Context, ImageCall) error
	output       []byte
	usage        images.Usage
	built        int
	creates      int
	settingReads int
	factReads    []string
	changeReads  [][2]string
	requests     []images.Request
	records      []ImageCall
}

func a1Ready() images.ProviderFacts { return images.ProviderFacts{Configured: true, Connected: true} }

func a1CopyUsage(usage images.Usage) images.Usage {
	clone := func(v *int) *int {
		if v == nil {
			return nil
		}
		n := *v
		return &n
	}
	return images.Usage{Input: clone(usage.Input), Output: clone(usage.Output), Total: clone(usage.Total)}
}

func a1NewRig(t *testing.T) *a1Rig {
	t.Helper()
	f := fixture.New(t)
	seedGrepWorkspace(t, f.Home, "alpha", "self")
	return a1RigFor(t, f, wu23Context(f))
}

func a1RigFor(t *testing.T, f fixture.Layout, ctx context.Context) *a1Rig {
	t.Helper()
	a := &a1Rig{t: t, layout: f, ctx: WithToolCallID(ctx, a1CallID), choice: &config.ImageCreationModel{Provider: a1Provider, Model: a1Model}, facts: a1Ready, output: a1PNG(t, 1, 1)}
	input, output, total := 23, 7, 30
	a.usage = images.Usage{Input: &input, Output: &output, Total: &total}
	a.reply = func(context.Context) (images.Result, error) {
		return images.Result{Data: bytes.Clone(a.output), Usage: a1CopyUsage(a.usage)}, nil
	}
	a.deps = CreateImageDeps{
		AgentHome: f.AgentHome, MaxPictureBytes: 20 * 1024 * 1024,
		Setting: func() *config.ImageCreationModel { a.settingReads++; return a.choice },
		Facts: func(provider string) images.ProviderFacts {
			a.factReads = append(a.factReads, provider)
			return a.facts()
		},
		CanChange: func(p, m string) *bool { a.changeReads = append(a.changeReads, [2]string{p, m}); return a.canChange },
		Caller: func(p string, recheck func() error) (images.Caller, error) {
			a.built++
			if a.choice == nil || p != a.choice.Provider {
				t.Errorf("caller provider = %q, selected pair = %+v", p, a.choice)
			}
			if a.buildErr != nil {
				return nil, a.buildErr
			}
			return a1CallerFunc(func(ctx context.Context, r images.Request) (images.Result, error) {
				a.creates++
				if recheck == nil {
					t.Error("missing final provider recheck")
				} else if err := recheck(); err != nil {
					return images.Result{}, err
				}
				if err := ctx.Err(); err != nil {
					return images.Result{}, err
				}
				snapshot := make([]images.Input, len(r.Images))
				for i, in := range r.Images {
					snapshot[i] = images.Input{Data: bytes.Clone(in.Data), MIMEType: in.MIMEType}
				}
				r.Images = snapshot
				a.requests = append(a.requests, r)
				return a.reply(ctx)
			}), nil
		},
		Record: func(ctx context.Context, c ImageCall) error {
			snapshot := c
			snapshot.Usage = a1CopyUsage(c.Usage)
			a.records = append(a.records, snapshot)
			if a.onRecord != nil {
				return a.onRecord(ctx, c)
			}
			return nil
		},
	}
	return a
}

func (a *a1Rig) run(args map[string]any) *ToolResult {
	a.t.Helper()
	tool := NewCreateImageTool(a.deps)
	if tool.Name() != "create_image" {
		a.t.Fatalf("tool name = %q, want create_image", tool.Name())
	}
	res := tool.Execute(a.ctx, args)
	if res == nil {
		a.t.Fatal("create_image returned nil result")
	}
	return res
}

func (a *a1Rig) args() map[string]any {
	return map[string]any{"prompt": a1Prompt, "name": "red-boat.png"}
}
func (a *a1Rig) workDir() string   { return TurnWorkspaceDir(a.ctx) }
func (a *a1Rig) outputDir() string { return filepath.Join(a.workDir(), "images") }

func (a *a1Rig) noSavedFile() {
	a.t.Helper()
	_, err := os.Stat(a.outputDir())
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		a.t.Fatal(err)
	}
	a1Entries(a.t, a.outputDir())
}

func (a *a1Rig) request(want images.Request) {
	a.t.Helper()
	if len(a.requests) != 1 || a.built != 1 || a.creates != 1 || a.settingReads != 1 {
		a.t.Fatalf("provider calls = (%d constructed, %d Create, %d sent), setting reads %d; want 1 each", a.built, a.creates, len(a.requests), a.settingReads)
	}
	// The boundary does not distinguish an absent list from an empty list.
	got := a.requests[0]
	if len(got.Images) == 0 && len(want.Images) == 0 {
		got.Images = nil
		want.Images = nil
	}
	if !reflect.DeepEqual(got, want) {
		a.t.Fatalf("request metadata: prompt=%q model=%q shape=%q quality=%q callID=%q; %d inputs; want %q/%q/%q/%q/%q and %d exact inputs", got.Prompt, got.Model, got.Shape, got.Quality, got.CallID, len(got.Images), want.Prompt, want.Model, want.Shape, want.Quality, want.CallID, len(want.Images))
	}
}

func (a *a1Rig) record(want images.Usage) {
	a.t.Helper()
	if len(a.requests) != 1 || len(a.records) != 1 {
		a.t.Fatalf("sent %d, counted %d, want one each", len(a.requests), len(a.records))
	}
	expected := ImageCall{CallID: a1CallID, Provider: a.choice.Provider, Model: a.choice.Model, Usage: want}
	if !reflect.DeepEqual(a.records[0], expected) {
		a.t.Fatalf("record=%+v, want %+v (usage values and absence must match)", a.records[0], expected)
	}
}

func (a *a1Rig) success(res *ToolResult, path, savedAs, text string) {
	a.t.Helper()
	if res.IsError || res.Err != nil || res.CreatedPicture == nil {
		a.t.Fatalf("saved picture must succeed: error=%t err=%v text=%q and CreatedPicture=%v", res.IsError, res.Err, res.ForLLM, res.CreatedPicture)
	}
	pic := res.CreatedPicture
	if pic.Path != path || pic.Shown {
		a.t.Fatalf("path=%q shown=%t, want %q and false", pic.Path, pic.Shown, path)
	}
	if savedAs == "" && pic.SavedAs != nil || savedAs != "" && (pic.SavedAs == nil || string(*pic.SavedAs) != savedAs) {
		a.t.Fatalf("SavedAs=%v, want %q (empty means absent)", pic.SavedAs, savedAs)
	}
	if res.ForLLM != text {
		a.t.Fatalf("success text=%q, want %q", res.ForLLM, text)
	}
	a1File(a.t, filepath.Join(a.workDir(), filepath.FromSlash(path)), a.output)
}

func a1WantRequest(shape, quality string, inputs ...images.Input) images.Request {
	return images.Request{Prompt: a1Prompt, Images: inputs, Shape: shape, Quality: quality, Model: a1Model, CallID: a1CallID}
}

func a1PutStarts(t *testing.T, dir string, entries ...images.Input) []any {
	t.Helper()
	paths := make([]any, len(entries))
	for i, v := range entries {
		// Deliberately misleading endings prove that type comes from content.
		paths[i] = fmt.Sprintf("starting-%d.txt", i+1)
		a1Write(t, filepath.Join(dir, paths[i].(string)), v.Data)
	}
	return paths
}

// FR-01, T-01: every explicit pair and every independently omitted option.
func TestA1CreateImagePassesShapeQualityAndDefaultsUnchanged(t *testing.T) {
	for _, shape := range []string{"", "square", "landscape", "portrait"} {
		for _, quality := range []string{"", "low", "medium", "high"} {
			t.Run(fmt.Sprintf("shape=%q quality=%q", shape, quality), func(t *testing.T) {
				a := a1NewRig(t)
				args := a.args()
				wantShape, wantQuality := "square", "medium"
				if shape != "" {
					args["shape"] = shape
					wantShape = shape
				}
				if quality != "" {
					args["quality"] = quality
					wantQuality = quality
				}
				res := a.run(args)
				if res.IsError || res.CreatedPicture == nil {
					t.Fatalf("valid parameter combination refused: %q", res.ForLLM)
				}
				a.request(a1WantRequest(wantShape, wantQuality))
			})
		}
	}
}

// FR-19–21, T-22–24, dataset Names: the saved ending follows the image bytes.
func TestA1CreateImageDerivesAndCorrectsNamesFromContent(t *testing.T) {
	pngData, jpegData, webpData := a1PNG(t, 1, 1), a1JPEG(t, 1, 1), a1WebP(t)
	longStem := "abcdefghijklmnopqrstuvwxyzabcdefghijklmn"
	for _, tc := range []struct {
		name, prompt, file, format string
		data                       []byte
	}{
		{"red-boat.png", a1Prompt, "red-boat.png", "", pngData},
		{"", a1Prompt, "a-small-red-boat.png", "", pngData},
		{"red-boat", a1Prompt, "red-boat.png", "", pngData},
		{"boat.tar.png", a1Prompt, "boat.tar.png", "", pngData},
		{"boat.PNG", a1Prompt, "boat.PNG", "", pngData},
		{"boat.jpeg", a1Prompt, "boat.jpeg", "", jpegData},
		{"boat.png", a1Prompt, "boat.jpg", "JPEG", jpegData},
		{"boat.webp", a1Prompt, "boat.jpg", "JPEG", jpegData},
		{"boat.jpg", a1Prompt, "boat.png", "PNG", pngData},
		{"boat.jpeg", a1Prompt, "boat.png", "PNG", pngData},
		{"boat.webp", a1Prompt, "boat.png", "PNG", pngData},
		{"boat.jpg", a1Prompt, "boat.webp", "WebP", webpData},
		{"boat.jpeg", a1Prompt, "boat.webp", "WebP", webpData},
		{"boat.png", a1Prompt, "boat.webp", "WebP", webpData},
		{"boat", a1Prompt, "boat.webp", "", webpData},
		{"boat.v2", a1Prompt, "boat.v2.png", "", pngData},
		{"boat.gif", a1Prompt, "boat.gif.png", "", pngData},
		{"", "Ein Schloß am Fluß", "ein-schloß-am-fluß.png", "", pngData},
		{"", "!!!", "picture.png", "", pngData},
		{"", "CON", "picture.png", "", pngData},
		{"   ", a1Prompt, "a-small-red-boat.png", "", pngData},
		{"", longStem + " over forty characters", longStem + ".png", "", pngData},
	} {
		t.Run(fmt.Sprintf("%s to %s from %s", tc.name, tc.file, tc.prompt), func(t *testing.T) {
			a := a1NewRig(t)
			a.output = tc.data
			args := map[string]any{"prompt": tc.prompt}
			if tc.name != "" {
				args["name"] = tc.name
			}
			path := "images/" + tc.file
			text := "Saved as " + path + "."
			if tc.format != "" {
				text += fmt.Sprintf("\nThe provider sent a %s, so the file ends in %s.", tc.format, filepath.Ext(tc.file))
			}
			a.success(a.run(args), path, tc.format, text)
			a1Entries(t, a.outputDir(), tc.file)
			a.record(a.usage)
		})
	}
}

// FR-19, FR-21, T-22/T-24, Names #7: the tool accepts a long name and
// reports the selected shortened collision name, not the requested name.
func TestA1CreateImageAcceptsAndNumbersAnOccupied255ByteName(t *testing.T) {
	a := a1NewRig(t)
	if err := os.Mkdir(a.outputDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	original := strings.Repeat("😀", 62) + "äz.png"
	want := strings.Repeat("😀", 61) + "ä (1).png"
	a1Write(t, filepath.Join(a.outputDir(), original), []byte("original"))
	args := a.args()
	args["name"] = original
	path := "images/" + want
	a.success(a.run(args), path, "", "Saved as "+path+".")
	a1File(t, filepath.Join(a.outputDir(), original), []byte("original"))
	a.request(a1WantRequest("square", "medium"))
}

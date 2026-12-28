//go:build s1seams

package agent

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageDefaultsReachProviderAndRoundDoesNot(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{B: 55, A: 255})
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	round := loopFixtureCall("round", "create_image", map[string]any{"prompt": "do not send", "name": "round.png", "shape": "round"})
	f := newLoopImageFixture(t,
		loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
		loopImageStep(round), loopImageTerminal())
	loopImageControl(t, f, server, picture)
	req := server.Requests()[0]
	// T-01 / FR-01, translated at the measured OpenRouter transport boundary.
	assert.Equal(t, "1:1", req.Fields["aspect_ratio"], "omitting shape must ask for square")
	assert.Equal(t, "medium", req.Fields["quality"], "omitting quality must ask for medium")
	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, turn, "invalid shape turn"))
	assertLoopImageRequests(t, server, "control")
	assert.True(t, f.liveEnd(t, sid, "round").IsError)
	assert.Equal(t, "error", f.savedCall(t, sid, "round").Status)
	assert.Contains(t, loopImageModelText(t, f, "round"), "shape")
	f.assertDisk(t, "round.png", nil)
	f.assertCount(t, sid, 0)
	assert.Empty(t, f.mediaFor(t, sid))
}

func TestA2CreateImageCapabilityUsesLastSuccessfulKnownAnswerOnly(t *testing.T) {
	for _, row := range []struct {
		name     string
		loads    int
		known    *bool
		edit     bool
		wantSend bool
	}{
		{name: "known no still creates", loads: 1, known: new(false), wantSend: true},
		{name: "known no refuses edit", loads: 1, known: new(false), edit: true},
		{name: "known yes sends edit", loads: 1, known: new(true), edit: true, wantSend: true},
		{name: "absent flag sends edit", loads: 1, edit: true, wantSend: true},
		{name: "not loaded sends edit", edit: true, wantSend: true},
		{name: "load failed after known no sends edit", loads: 2, known: new(false), edit: true, wantSend: true},
	} {
		t.Run(row.name, func(t *testing.T) {
			picture := imagefixture.Picture(t, color.NRGBA{B: 177, A: 255})
			starting := imagefixture.Picture(t, color.NRGBA{R: 224, A: 255})
			server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
			args := map[string]any{"prompt": "target", "name": "target.png"}
			if row.edit {
				args["images"] = []string{"starting.png"}
			}
			f := newLoopImageFixture(t,
				loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
				loopImageStep(loopFixtureCall("target", "create_image", args)), loopImageTerminal())
			require.NoError(t, os.WriteFile(filepath.Join(f.workDir, "starting.png"), starting, 0o600))
			var requestedLists int
			models := providers.NewImageModels(func(context.Context, string) ([]images.Model, error) {
				requestedLists++
				if requestedLists == 2 {
					return nil, errors.New("fixture image list unavailable")
				}
				return []images.Model{{ID: imagefixture.Model, Name: "Recorded image fixture model", CanChange: row.known}}, nil
			})
			// Use the very model-list service Settings shares with the loop; only
			// the remote list is simulated. A picture request still uses real HTTP.
			f.loop.SetSysagentDeps(&systools.Deps{CredStore: f.cred, ImageModels: models})
			for i := 0; i < row.loads; i++ {
				list := models.List(context.Background(), f.loop.GetConfig(), f.cred, imagefixture.Provider)
				require.Len(t, list.Groups, 1, "fixture: the connection is selectable, so the list source is reached")
				assert.Equal(t, i == 1, list.Groups[0].ListFailed)
			}
			loopImageControl(t, f, server, picture)
			sid, turn := f.start(t, loopImageChat)
			require.NoError(t, loopImageAwait(t, turn, "S-46 capability turn"))
			assert.Equal(t, row.loads, requestedLists, "a picture never loads the list just to guess capability")
			if !row.wantSend {
				assertLoopImageRequests(t, server, "control")
				f.assertCount(t, sid, 0)
				f.assertDisk(t, "target.png", nil)
				assert.Empty(t, f.mediaFor(t, sid))
				assertLoopImageFailure(t, f, sid, "target", "not_set_up",
					fmt.Sprintf("%s can only create pictures, not change them. Choose another image model.", imagefixture.Model), loopImageFixSetup)
				return
			}
			assertLoopImageRequests(t, server, "control", "target")
			request := server.Requests()[1]
			if row.edit {
				assert.Equal(t, []any{map[string]any{"type": "image_url", "image_url": map[string]any{
					"url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(starting),
				}}}, request.Fields["input_references"], "the chosen existing picture goes to the measured OpenRouter edit endpoint")
			} else {
				assert.NotContains(t, request.Fields, "input_references")
			}
			f.assertDisk(t, "target.png", picture)
			f.assertCount(t, sid, 1)
			loopImageAssertResult(t, f, sid, "target", "target.png", true)
		})
	}
}

func TestA2CreateImageOwnAddressAndSignedOutMakeNoRequest(t *testing.T) {
	for _, row := range []struct{ name, kind, reason, message string }{
		{"signed out", "sign_in_again", "OpenRouter is signed out in Omnipus, so no picture was made. Sign in or enter the key again.", loopImageNoRequest},
		{"own address", "not_set_up", "I can't make pictures with OpenRouter: it uses its own address, and pictures only work with the original one.", loopImageFixSetup},
	} {
		t.Run(row.name, func(t *testing.T) {
			picture := imagefixture.Picture(t, color.NRGBA{R: 126, A: 255})
			server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
			f := newLoopImageFixture(t,
				loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
				loopImageStep(loopImageCall("bad-connection", "must not send", "no-picture.png")), loopImageTerminal())
			loopImageControl(t, f, server, picture)
			// The preceding turn has joined. No new turn reads the store or
			// connection until after the configured connection state changes.
			if row.name == "signed out" {
				require.NoError(t, f.cred.Set(loopImageCredRef, ""))
			} else {
				old := f.loop.GetConfig()
				next := *old
				next.Providers = append([]*config.ModelConfig(nil), old.Providers...)
				row := *next.Providers[0]
				row.APIBase = server.URL
				next.Providers[0] = &row
				f.loop.mu.Lock()
				f.loop.cfg = &next
				f.loop.mu.Unlock()
			}
			sid, turn := f.start(t, loopImageChat)
			require.NoError(t, loopImageAwait(t, turn, "refused connection"))
			assertLoopImageRequests(t, server, "control")
			assertLoopImageFailure(t, f, sid, "bad-connection", row.kind, row.reason, row.message)
			f.assertCount(t, sid, 0)
			f.assertDisk(t, "no-picture.png", nil)
		})
	}
}

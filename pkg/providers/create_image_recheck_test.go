//go:build s1seams

package providers

import (
	"context"
	"image/color"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageRechecksRemovedSignedOutAndOwnAddressBeforeSending(t *testing.T) {
	const ref = "FIXTURE_IMAGE_CONNECTION"
	picture := imagefixture.Picture(t, color.NRGBA{B: 122, A: 255})
	reply := func(imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
	}
	oldAddress, newAddress := imagefixture.NewServer(t, reply), imagefixture.NewServer(t, reply)
	selected := oldAddress
	imagefixture.WithAddress(t, func(_, _ string) string { return selected.URL })
	for _, row := range []struct {
		name string
		want images.FailureCase
	}{
		{"original endpoint control", ""},
		{"other endpoint control", ""},
		{"removed", images.CaseProviderRemoved},
		{"signed out", images.CaseSignedOut},
		{"own address", images.CaseOwnAddress},
		{"key replaced", images.CaseSignedOut},
	} {
		t.Run(row.name, func(t *testing.T) {
			selected = oldAddress
			if row.name == "other endpoint control" {
				selected = newAddress
			}
			selectedCount := len(selected.Requests())
			store := newTestOAuthStore(t)
			t.Cleanup(store.Close)
			require.NoError(t, store.Set(ref, "fixture-inert-original"))
			cfg := &config.Config{Providers: []*config.ModelConfig{{
				Provider: imagefixture.Provider, Model: imagefixture.Model,
				AuthMethod: config.AuthMethodAPIKey, APIKeyRef: ref,
			}}}
			var rechecked int
			caller, err := NewImageCaller(imagefixture.Provider, 1<<20, func() (*config.Config, *credentials.Store) { return cfg, store }, func() error {
				rechecked++
				switch row.name {
				case "removed":
					cfg = &config.Config{}
				case "signed out":
					return store.Set(ref, "")
				case "own address":
					cfg.Providers[0].APIBase = newAddress.URL
				case "key replaced":
					return store.Set(ref, "fixture-inert-replacement")
				}
				return nil
			})
			require.NoError(t, err, "the original stored provider was usable before the change")
			oldCount, newCount := len(oldAddress.Requests()), len(newAddress.Requests())
			got, err := caller.Create(context.Background(), images.Request{
				Model: imagefixture.Model, Shape: "square", Quality: "medium", Prompt: row.name,
			})
			require.Equal(t, 1, rechecked)
			if row.want == "" {
				require.NoError(t, err)
				calls := selected.Requests()[selectedCount:]
				require.Len(t, calls, 1, "positive control: allowed address gets a real request")
				assert.Equal(t, http.MethodPost, calls[0].Method)
				assert.Equal(t, "/api/v1/images", calls[0].Path)
				assert.Equal(t, row.name, calls[0].Fields["prompt"])
				assert.Equal(t, picture, got.Data)
				return
			}
			var failure *images.Error
			require.ErrorAs(t, err, &failure)
			assert.Equal(t, row.want, failure.Case)
			assert.Len(t, oldAddress.Requests(), oldCount, "no new request reaches the earlier address")
			assert.Len(t, newAddress.Requests(), newCount, "no request reaches the newly entered address")
		})
	}
}

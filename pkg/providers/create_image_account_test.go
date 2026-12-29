//go:build s1seams

package providers

import (
	"context"
	"image/color"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageRechecksChatGPTAccountWithoutRejectingTokenRenewal(t *testing.T) {
	const provider, model = "openai-chatgpt", "gpt-image-2"
	picture := imagefixture.Picture(t, color.NRGBA{G: 113, A: 255})
	server := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{"input_tokens":20,"output_tokens":343,"total_tokens":363}`)}
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return server.URL })
	for _, row := range []struct {
		name, before, after string
		wantSent            bool
	}{
		{"changed account", "account-a", "account-b", false},
		{"renewed token for same account", "account-a", "account-a", true},
		{"both accounts without an id", "", "", true},
	} {
		t.Run(row.name, func(t *testing.T) {
			store := newTestOAuthStore(t)
			t.Cleanup(store.Close)
			cfg := &config.Config{Providers: []*config.ModelConfig{{
				Provider: provider, Model: model, AuthMethod: config.AuthMethodSignIn,
			}}}
			before := OAuthCredential{AccessToken: "fixture-explicitly-not-a-token-before", AccountID: row.before, ExpiresAt: time.Now().Add(time.Hour)}
			after := OAuthCredential{AccessToken: "fixture-explicitly-not-a-token-after", AccountID: row.after, ExpiresAt: before.ExpiresAt}
			require.NoError(t, WriteStoreOAuthCredential(provider, store, before))
			checked := 0
			caller, err := NewImageCaller(provider, 1<<20, func() (*config.Config, *credentials.Store) { return cfg, store }, func() error {
				// The actual caller has read the sign-in. Change the real isolated store at its last check, before HTTP.
				checked++
				return WriteStoreOAuthCredential(provider, store, after)
			})
			require.NoError(t, err)
			start := len(server.Requests())
			got, err := caller.Create(context.Background(), images.Request{Model: model, Shape: "square", Quality: "medium", Prompt: row.name})
			require.Equal(t, 1, checked)
			requests := server.Requests()[start:]
			if !row.wantSent {
				var failure *images.Error
				require.ErrorAs(t, err, &failure)
				assert.Equal(t, images.CaseSignedOut, failure.Case)
				assert.Equal(t, images.KindSignInAgain, failure.Kind())
				assert.Empty(t, requests, "the same server must see the two same-account controls but never this request")
				return
			}
			require.NoError(t, err)
			require.Len(t, requests, 1)
			assert.Equal(t, http.MethodPost, requests[0].Method)
			assert.Equal(t, "/backend-api/codex/images/generations", requests[0].Path)
			assert.Equal(t, row.name, requests[0].Fields["prompt"])
			assert.Equal(t, picture, got.Data)
		})
	}
}

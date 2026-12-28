//go:build s1seams

package images

import (
	"context"
	"image/color"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageAddressHookReceivesProviderAndOriginalAddress(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{B: 97, A: 255})
	s := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
	})
	var seen [][2]string
	imagefixture.WithAddress(t, func(provider, original string) string {
		seen = append(seen, [2]string{provider, original})
		return s.URL
	})
	caller, err := NewCaller(Connection{Provider: imagefixture.Provider, APIKey: "synthetic-only",
		MaxPictureBytes: 4096, Recheck: func() error { return nil }})
	require.NoError(t, err)
	got, err := caller.Create(context.Background(), Request{
		Prompt: "local image request", Shape: "square", Quality: "medium", Model: imagefixture.Model,
	})
	require.NoError(t, err)
	assert.Equal(t, picture, got.Data)
	requests := s.Requests()
	require.Len(t, requests, 1, "Q6: the real HTTP client must reach the local server exactly once")
	assert.Equal(t, "POST", requests[0].Method)
	assert.Equal(t, "/api/v1/images", requests[0].Path)
	assert.Equal(t, "local image request", requests[0].Fields["prompt"])
	assert.Equal(t, [][2]string{{"openrouter", "https://openrouter.ai/api/v1/images"}}, seen,
		"Q6: the hook receives provider id and actual original address, not credentials or an empty sentinel")
}

func TestA2CreateImageAddressHookRefusesForeignAddressBeforeUse(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{G: 165, A: 255})
	s := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
	})
	address := s.URL
	imagefixture.WithAddress(t, func(_, _ string) string { return address })
	conn := Connection{Provider: imagefixture.Provider, APIKey: "synthetic-only",
		MaxPictureBytes: 4096, Recheck: func() error { return nil }}
	caller, err := NewCaller(conn)
	require.NoError(t, err, "same valid connection must be accepted with the loopback address")
	got, err := caller.Create(context.Background(), Request{
		Prompt: "positive address control", Shape: "square", Quality: "medium", Model: imagefixture.Model,
	})
	require.NoError(t, err)
	require.Equal(t, picture, got.Data)
	require.Len(t, s.Requests(), 1)

	// A documentation-only network, never dialed by the test. The developer's
	// tagged hook documents synchronous refusal (panic) at construction.
	address = "http://192.0.2.7:1"
	require.Panics(t, func() { _, _ = NewCaller(conn) }, "Q6: foreign address must be refused before a Caller can send to it")
	assert.Len(t, s.Requests(), 1, "refusal must not fall through to a second loopback request")
}

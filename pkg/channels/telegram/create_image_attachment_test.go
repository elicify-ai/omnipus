//go:build s1seams

package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mymmrac/telego"
	ta "github.com/mymmrac/telego/telegoapi"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/media/mediatest"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

type a2TelegramPhotoTransport func(*http.Request) (*http.Response, error)

func (fn a2TelegramPhotoTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

// T-32 connector control: the actual Telegram photo handler still downloads
// the selected photo and publishes a legacy media ref. Only Telegram's remote
// API/file service is replaced; no DNS, external network or real account.
func TestA2CreateImageTelegramPhotoStillEntersChatAsAnAttachment(t *testing.T) {
	const host, fileName = "telegram-photo-fixture.invalid", "selected-photo.jpg"
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	photo := imagefixture.TelegramPhoto(t)
	var downloaded []string
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = a2TelegramPhotoTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.Hostname() != host || !strings.HasSuffix(req.URL.Path, "/"+fileName) {
			return nil, fmt.Errorf("Telegram fixture refused an unexpected file request")
		}
		downloaded = append(downloaded, req.Method+" "+fileName)
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"image/jpeg"}},
			Body: io.NopCloser(bytes.NewReader(photo)), Request: req}, nil
	})
	var chosen []string
	api := &stubCaller{callFn: func(_ context.Context, address string, data *ta.RequestData) (*ta.Response, error) {
		if !strings.HasSuffix(address, "/getFile") {
			return nil, fmt.Errorf("Telegram fixture expected the getFile method")
		}
		var request telego.GetFileParams
		if err := json.Unmarshal(data.BodyRaw, &request); err != nil {
			return nil, err
		}
		chosen = append(chosen, request.FileID)
		payload, err := json.Marshal(telego.File{FileID: request.FileID, FilePath: fileName})
		if err != nil {
			return nil, err
		}
		return &ta.Response{Ok: true, Result: payload}, nil
	}}
	bot, err := telego.NewBot(testToken, telego.WithAPIServer("https://"+host), telego.WithAPICaller(api),
		telego.WithRequestConstructor(&stubConstructor{}), telego.WithDiscardLogger())
	require.NoError(t, err)
	messageBus := bus.NewMessageBus()
	t.Cleanup(messageBus.Close)
	ms := mediatest.NewFileMediaStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ch := &TelegramChannel{BaseChannel: channels.NewBaseChannel("telegram", nil, messageBus, nil), bot: bot, ctx: ctx}
	ch.SetMediaStore(ms)
	require.NoError(t, ch.handleMessage(ctx, &telego.Message{
		MessageID: 2, Caption: "A photo from the person", Chat: telego.Chat{ID: 91, Type: "private"}, From: &telego.User{ID: 91},
		Photo: []telego.PhotoSize{{FileID: "small-thumbnail", Width: 4, Height: 4}, {FileID: "full-photo", Width: 16, Height: 16}},
	}))
	require.Equal(t, []string{"full-photo"}, chosen)
	require.Equal(t, []string{"GET selected-photo.jpg"}, downloaded)
	select {
	case msg, open := <-messageBus.InboundChan():
		require.True(t, open)
		require.Equal(t, "telegram", msg.Channel)
		require.Equal(t, "A photo from the person\n[image: photo]", msg.Content)
		require.Len(t, msg.Media, 1)
		require.True(t, strings.HasPrefix(msg.Media[0], "media://"))
		require.False(t, media.IsWorkspaceRef(msg.Media[0]), "a chat-app photo is not mislabeled as a Library upload")
		path, metadata, resolveErr := ms.ResolveWithMetaOpts(msg.Media[0], media.ResolveOpts{})
		require.NoError(t, resolveErr)
		require.Equal(t, "telegram", metadata.Source)
		require.Equal(t, "photo.jpg", metadata.Filename)
		got, readErr := os.ReadFile(path)
		require.NoError(t, readErr)
		require.Equal(t, photo, got, "original bytes reach the real inbound bus without any Library staging")
	case <-ctx.Done():
		t.Fatal("real Telegram channel did not publish the downloaded photo")
	}
}

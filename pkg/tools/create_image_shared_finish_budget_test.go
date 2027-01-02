//go:build s1seams

package tools

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

// The caller runs the real full check. The fixture keeps that check callback
// in progress for a fixed virtual duration before returning its result.
type timedPictureCheckContext struct {
	context.Context
	check func(func([]byte) error, []byte) error
}

func (c timedPictureCheckContext) Value(key any) any {
	value := c.Context.Value(key)
	if check, ok := value.(func([]byte) error); ok {
		return func(data []byte) error { return c.check(check, data) }
	}
	return value
}

func TestCreateImageSharesValidationAndCountingBudget(t *testing.T) {
	const budget, slowCheck = 10 * time.Second, 6 * time.Second
	picture := a1PNG(t, 1, 1)
	peer := imagefixture.NewServer(t, func(imagefixture.Request) imagefixture.Reply {
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(picture, `{}`)}
	})
	imagefixture.WithAddress(t, func(_, _ string) string { return peer.URL })
	synctest.Test(t, func(t *testing.T) {
		a := a1NewRig(t)
		a.output = picture
		a.deps.FinishLimit = budget
		var checkStart, checkEnd, countDeadline, countEnd time.Time
		var countErr error
		var counts int
		a.deps.Caller = func(provider string, recheck func() error) (images.Caller, error) {
			caller, err := images.NewCaller(images.Connection{
				Provider: provider, APIKey: "fixture-image-key", MaxPictureBytes: 1 << 20, Recheck: recheck,
			})
			if err != nil {
				return nil, err
			}
			return a1CallerFunc(func(ctx context.Context, req images.Request) (images.Result, error) {
				return caller.Create(timedPictureCheckContext{Context: ctx, check: func(check func([]byte) error, data []byte) error {
					checkStart = time.Now()
					err := check(data)
					time.Sleep(slowCheck) // synctest advances the clock, not wall time.
					checkEnd = time.Now()
					return err
				}}, req)
			}), nil
		}
		a.deps.Record = func(ctx context.Context, call ImageCall) error {
			counts++
			require.Equal(t, a1CallID, call.CallID)
			var ok bool
			countDeadline, ok = ctx.Deadline()
			require.True(t, ok, "busy recorder must have a deadline")
			<-ctx.Done()
			countErr, countEnd = ctx.Err(), time.Now()
			return countErr
		}
		a.success(a.run(a.args()), "images/red-boat.png", "", "Saved as images/red-boat.png.")
		require.Len(t, peer.Requests(), 1)
		require.Equal(t, 1, counts)
		require.False(t, checkStart.IsZero(), "the real provider called the full check")
		require.Equal(t, slowCheck, checkEnd.Sub(checkStart))
		require.ErrorIs(t, countErr, context.DeadlineExceeded)
		require.Equal(t, budget, countDeadline.Sub(checkStart), "counting spends only the rest of the full check's budget")
		require.Equal(t, budget, countEnd.Sub(checkStart), "a busy recorder cannot delay saving past the shared limit")
	})
}

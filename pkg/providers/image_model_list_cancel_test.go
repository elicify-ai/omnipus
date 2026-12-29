package providers

import (
	"context"
	"errors"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/stretchr/testify/require"
)

// A caller
// abandoning a request is not a new answer about the provider's capabilities.
// A real provider failure or its own deadline is a new, unknown result.
func TestLaneB22310ImageModelListCancellationIsNotAProviderAnswer(t *testing.T) {
	const provider, model = "openrouter", "fixture/create-only"
	for _, tc := range []struct {
		name       string
		callerStop bool
		ownTimeout bool
	}{
		{name: "caller leaves Settings", callerStop: true},
		{name: "server returns an error"},
		{name: "load hits its own deadline", ownTimeout: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := laneB1FactsStore(t)
			laneB1StoreValue(t, store, laneB1FactsRef, laneB1FakeKey)
			cfg := &config.Config{Providers: []*config.ModelConfig{laneB1FactRow(provider, laneB1FactsRef, "")}}
			entered := make(chan struct{})
			loads := 0
			list := NewImageModels(func(ctx context.Context, _ string) ([]images.Model, error) {
				loads++
				switch loads {
				case 1:
					return []images.Model{{ID: model, Name: "Create only", CanChange: new(false)}}, nil
				case 2:
					if tc.callerStop {
						close(entered)
						<-ctx.Done()
						return nil, ctx.Err()
					}
					if tc.ownTimeout {
						own, cancel := context.WithTimeout(ctx, 0)
						defer cancel()
						return nil, own.Err()
					}
					return nil, errors.New("fixture: model server returned 503")
				case 3:
					return []images.Model{{ID: model, Name: "Editing enabled", CanChange: new(true)}}, nil
				default:
					return nil, errors.New("fixture: unexpected list request")
				}
			})
			require.Nil(t, list.CanChange(provider, model), "before the initial load")
			first := list.List(t.Context(), cfg, store, provider)
			require.Len(t, first.Groups, 1)
			require.Equal(t, provider, first.Groups[0].Provider)
			require.False(t, first.Groups[0].ListFailed)
			require.Len(t, first.Groups[0].Models, 1)
			require.Equal(t, model, first.Groups[0].Models[0].Id)
			require.Equal(t, new(false), first.Groups[0].Models[0].CanChange)
			require.Equal(t, new(false), list.CanChange(provider, model), "the loader established create-only")
			require.Equal(t, 1, loads)

			caller, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.callerStop {
				go func() {
					select {
					case <-entered:
						cancel() // only after the load actually began
					case <-caller.Done():
					}
				}()
			}
			second := list.List(caller, cfg, store, provider)
			require.Equal(t, 2, loads, "second load really asked the loader")
			if tc.callerStop {
				require.ErrorIs(t, caller.Err(), context.Canceled)
				// Use a nonfatal check so the retry is driven even on the pre-fix code.
				if got := list.CanChange(provider, model); got == nil || *got {
					t.Errorf("cancelled Settings load lost create-only capability: got %v, want explicit false", got)
				}
			} else {
				require.NoError(t, caller.Err(), "a real load failure must not be caller cancellation")
				require.Len(t, second.Groups, 1)
				require.True(t, second.Groups[0].ListFailed)
				require.NotNil(t, second.Groups[0].Models)
				require.Empty(t, second.Groups[0].Models)
				require.Nil(t, list.CanChange(provider, model), "actual load failure invalidates the last result")
			}
			again := list.List(t.Context(), cfg, store, provider)
			require.Equal(t, 3, loads, "the cancellation/failure must not be reused as a provider answer")
			require.Len(t, again.Groups, 1)
			require.False(t, again.Groups[0].ListFailed)
			require.Len(t, again.Groups[0].Models, 1)
			require.Equal(t, "Editing enabled", again.Groups[0].Models[0].Name)
			require.Equal(t, new(true), list.CanChange(provider, model), "fresh load updates capabilities")
		})
	}
}

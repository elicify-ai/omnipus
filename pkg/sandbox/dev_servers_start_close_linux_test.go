//go:build linux

package sandbox

import (
	"context"
	"fmt"
	"reflect"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func reserveStartCompat(reg *DevServerRegistry, agentID string, port int32) (string, int32, error) {
	m := reflect.ValueOf(reg).MethodByName("ReserveStart")
	if !m.IsValid() {
		return reg.ReservePort(agentID, port, port, port, 1)
	}
	out := m.Call([]reflect.Value{
		reflect.ValueOf(agentID), reflect.ValueOf(port), reflect.ValueOf(port), reflect.ValueOf(port), reflect.ValueOf(1),
	})
	token, ok := out[0].Interface().(string)
	if !ok {
		return "", 0, fmt.Errorf("ReserveStart returned an unexpected token type %s", out[0].Type())
	}
	assigned, ok := out[1].Interface().(int32)
	if !ok {
		return "", 0, fmt.Errorf("ReserveStart returned an unexpected port type %s", out[1].Type())
	}
	if value := out[2].Interface(); value != nil {
		err, ok := value.(error)
		if !ok {
			return "", 0, fmt.Errorf("ReserveStart returned an unexpected error type %T", value)
		}
		return token, assigned, err
	}
	return token, assigned, nil
}

func stopUntrackedCompat(reg *DevServerRegistry, token string, pid int) error {
	m := reflect.ValueOf(reg).MethodByName("StopUntracked")
	if !m.IsValid() {
		return fmt.Errorf("dev server registry has no StopUntracked")
	}
	switch m.Type().NumIn() {
	case 1:
		m.Call([]reflect.Value{reflect.ValueOf(pid)})
	case 2:
		m.Call([]reflect.Value{reflect.ValueOf(token), reflect.ValueOf(pid)})
	default:
		return fmt.Errorf("unexpected StopUntracked input count %d", m.Type().NumIn())
	}
	return nil
}

func releaseReservationCompat(reg *DevServerRegistry, token string) {
	m := reflect.ValueOf(reg).MethodByName("ReleaseReservation")
	if m.IsValid() && m.Type().NumIn() == 1 {
		m.Call([]reflect.Value{reflect.ValueOf(token)})
		return
	}
	reg.Unregister(token)
}

func TestPreviewRegistry_CloseWaitsForStartUnderWay(t *testing.T) {
	t.Run("confirmed_process_stops_before_close_returns", func(t *testing.T) {
		previewprocess.AdoptOrphans(t)
		reg := NewDevServerRegistry()
		port := previewprocess.FreePort(t)
		token, assigned, err := reserveStartCompat(reg, "agent", port)
		require.NoError(t, err)
		require.Equal(t, port, assigned)

		f := previewprocess.New(t, t.TempDir())
		const body = "server started while close was waiting"
		process, _ := f.Start("serve-hold-term", strconv.Itoa(int(port)), "", body)
		previewprocess.RequireListening(t, port, body)

		closed := make(chan struct{})
		var closeElapsed time.Duration
		var exitedAtClose bool
		closeStart := time.Now()
		go func() {
			reg.Close()
			closeElapsed = time.Since(closeStart)
			exitedAtClose = process.Exited()
			close(closed)
		}()
		ctx, cancel := context.WithTimeout(t.Context(), previewprocess.SetupLimit)
		defer cancel()
		require.NoError(t, previewprocess.Until(ctx, func() bool {
			reg.mu.Lock()
			defer reg.mu.Unlock()
			_, still := reg.entries[token]
			return reg.closed && !still
		}), "Close must retire the pending reservation")

		select {
		case <-closed:
			t.Fatal("Close returned while a start was under way")
		case <-time.After(100 * time.Millisecond):
		}
		require.False(t, process.Exited(), "the process must still exist while the start is under way")
		require.False(t, reg.ConfirmReservation(token, process.PID, "npm run dev"),
			"a closed registry must not confirm the start")
		require.False(t, process.Exited(), "the process must still exist before its stop")

		stopped := make(chan error, 1)
		go func() {
			stopped <- stopUntrackedCompat(reg, token, process.PID)
		}()
		select {
		case <-closed:
			require.True(t, exitedAtClose, "Close returned before the confirmed process was gone")
			require.True(t, process.Exited(), "the confirmed process must be gone when Close returns")
			require.LessOrEqual(t, closeElapsed, 6500*time.Millisecond, "Close waited longer than about six seconds")
		case <-time.After(6500 * time.Millisecond):
			t.Fatal("Close did not return within about six seconds")
		}
		select {
		case err := <-stopped:
			require.NoError(t, err)
		case <-time.After(time.Second):
			t.Fatal("StopUntracked did not finish after Close returned")
		}
		require.NoError(t, previewprocess.BindError(port), "the stopped port must be reusable")
		require.Zero(t, reg.Count())
	})

	t.Run("release_reservation_lets_close_return", func(t *testing.T) {
		reg := NewDevServerRegistry()
		port := previewprocess.FreePort(t)
		token, assigned, err := reserveStartCompat(reg, "agent", port)
		require.NoError(t, err)
		require.Equal(t, port, assigned)
		closed := make(chan struct{})
		go func() {
			reg.Close()
			close(closed)
		}()
		ctx, cancel := context.WithTimeout(t.Context(), previewprocess.SetupLimit)
		defer cancel()
		require.NoError(t, previewprocess.Until(ctx, func() bool {
			reg.mu.Lock()
			defer reg.mu.Unlock()
			_, still := reg.entries[token]
			return reg.closed && !still
		}), "Close must begin while the reservation is held")
		select {
		case <-closed:
			t.Fatal("Close returned while a reservation was under way")
		case <-time.After(100 * time.Millisecond):
		}
		releaseReservationCompat(reg, token)
		select {
		case <-closed:
		case <-time.After(2 * time.Second):
			t.Fatal("Close did not return after the reservation was released")
		}
		require.Zero(t, reg.Count())
		require.NoError(t, previewprocess.BindError(port), "the released port must be reusable")
	})
}

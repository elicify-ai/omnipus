//go:build linux

package tools

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

func TestPreviewStopOutcome_CancelDoesNotSayStoppedWhenHardStopFails(t *testing.T) {
	_, work, home := cacheToolFixture(t)
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	gate, ok := any(reg).(interface{ SetPreviewHardStopHookForTest(fn func() error) })
	if !ok {
		t.Fatal("BLOCKED: preview hard-stop refusal gate not implemented — required by repair order row 3")
	}
	gate.SetPreviewHardStopHookForTest(func() error { return unix.EPERM })
	p := prepareRepairPreview(t, reg, work, home, "self", "stop-fails", "idle-ignore", "", "")
	p.launch()
	process := p.fixture.Ready("parent")
	p.cancel()
	result := p.await(t, 6*time.Second)
	require.False(t, process.Exited(), "control: the refused hard stop did not end the fixture")
	require.True(t, result.IsError)
	require.Contains(t, strings.ToLower(result.ForLLM), "still running")
	require.NotContains(t, result.ForLLM, "the server was stopped too")
	require.NotContains(t, result.ForLLM, "/preview/")
}

func TestPreviewStopOutcome_JoinedCallersSeeSameFailureAndLinkDies(t *testing.T) {
	_, work, home := cacheToolFixture(t)
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	stop, ok := any(reg).(interface {
		StopPreview(token string) error
		SetPreviewHardStopHookForTest(fn func() error)
		SetPreviewStopJoinObserverForTest(fn func())
	})
	if !ok {
		t.Fatal("BLOCKED: shared preview stop outcome and refusal/join observation not implemented — required by repair order row 3")
	}
	hardStop, joined, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	releaseStop := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseStop)
	stop.SetPreviewStopJoinObserverForTest(sync.OnceFunc(func() { close(joined) }))
	atHardStop := sync.OnceFunc(func() { close(hardStop) })
	stop.SetPreviewHardStopHookForTest(func() error {
		atHardStop()
		<-release
		return unix.EPERM
	})
	p := prepareRepairPreview(t, reg, work, home, "self", "joined-stop", "serve-ignore", "", previewStartupBody)
	p.launch()
	process := p.fixture.Ready("parent")
	result := p.await(t, 3*time.Second)
	require.False(t, result.IsError, "%s", result.ForLLM)
	var link struct {
		Path string `json:"path"`
	}
	require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &link))
	parts := strings.Split(strings.Trim(link.Path, "/"), "/")
	require.Len(t, parts, 3)
	token := parts[2]
	require.NotNil(t, reg.Lookup(token), "control: the issued link must resolve before stopping")
	first, second := make(chan error, 1), make(chan error, 1)
	defer releaseStop()
	go func() { first <- stop.StopPreview(token) }()
	awaitPreviewEvent(t, hardStop, 5*time.Second, "hard stop was not reached")
	go func() { second <- stop.StopPreview(token) }()
	awaitPreviewEvent(t, joined, previewprocess.SetupLimit, "second caller did not join the first stop")
	require.Nil(t, reg.Lookup(token), "link must stop resolving even before process cleanup finishes")
	releaseStop()
	var firstErr, secondErr error
	select {
	case firstErr = <-first:
	case <-time.After(previewprocess.SetupLimit):
		t.Fatal("first stop caller did not receive an answer")
	}
	select {
	case secondErr = <-second:
	case <-time.After(previewprocess.SetupLimit):
		t.Fatal("joined stop caller did not receive an answer")
	}
	require.ErrorContains(t, firstErr, "still running")
	require.EqualError(t, secondErr, firstErr.Error())
	require.False(t, process.Exited(), "control: refused hard stop left a live fixture")
	require.Nil(t, reg.Lookup(token), "link must stay dead after the failed stop")
}

func awaitPreviewEvent(t *testing.T, event <-chan struct{}, bound time.Duration, message string) {
	t.Helper()
	select {
	case <-event:
	case <-time.After(bound):
		t.Fatal(message)
	}
}

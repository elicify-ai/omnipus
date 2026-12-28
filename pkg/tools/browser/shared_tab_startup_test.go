package browser

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Only the Chrome process and CDP edges are fake. In particular, neither
// creating a tab nor assigning it to a viewer or a tool is simulated here.
// The first pipe launch holds before Chrome has returned a root context; a
// test that stalls createTabFn instead would miss the cold-start window.
type sharedTabStartup struct {
	mgr      *BrowserManager
	ctx      context.Context
	starting chan struct{}
	release  chan struct{}
	unblock  sync.Once
	requests sync.WaitGroup
}

func newSharedTabStartup(t *testing.T, firstLaunchErr error) *sharedTabStartup {
	t.Helper()
	home := t.TempDir()
	cfg, err := DefaultConfig()
	require.NoError(t, err)
	cfg.Enabled = true
	cfg.Headless = true
	cfg.ExecPath = fakeChromeBinary(t)
	cfg.ProfileDir = filepath.Join(home, "profile")
	// Use the fake binary's version without spawning a real subprocess inside the test clock.
	chromeMajorCache.Store(cfg.ExecPath, "152")
	t.Cleanup(func() { chromeMajorCache.Delete(cfg.ExecPath) })
	m, err := NewBrowserManager(cfg, security.NewSSRFChecker(nil))
	require.NoError(t, err)
	coord := NewBrowserCoordinator(home, cfg)
	m.AttachSharedChrome(coord, testKey)
	m.memoryPressureFn = func(int) (bool, bool) { return false, true }
	m.tabFocusFn = func(context.Context, ...tabAction) error { return nil }
	newTab, _ := fakeTabFactory()
	m.createTabFn = func(parent context.Context, id target.ID) (*tabEntry, error) {
		tab, err := newTab(parent, id)
		if err == nil {
			// Every page has a different address, including pages in another set.
			tab.url = "https://cold-start.test/" + string(tab.targetID)
			// The page context must not start a program either. With the default
			// allocator, the view's page watch starts whatever Chrome is
			// installed, and its end does not fit into the test clock.
			tab.cancel()
			alloc, stopAlloc := chromedp.NewExecAllocator(context.Background(), chromedp.ExecPath(filepath.Join(home, "no-chrome")))
			pageCtx, cancelPage := chromedp.NewContext(alloc)
			tab.ctx, tab.cancel = pageCtx, func() {
				cancelPage()
				stopAlloc()
			}
		}
		return tab, err
	}

	ctx, cancel := context.WithCancel(context.Background())
	f := &sharedTabStartup{mgr: m, ctx: ctx, starting: make(chan struct{}), release: make(chan struct{})}
	var launches atomic.Int32
	coord.pipeLauncher = func(ctx context.Context, _ string, _ pipeLaunchConfig) (*pipeLaunchResult, error) {
		if launches.Add(1) == 1 {
			close(f.starting)
			select {
			case <-f.release:
				if firstLaunchErr != nil {
					return nil, firstLaunchErr
				}
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		root, cancelRoot := context.WithCancel(context.Background())
		return &pipeLaunchResult{rootCtx: root, cancel: cancelRoot}, nil
	}
	t.Cleanup(func() {
		cancel()
		f.finishLaunch()
		f.requests.Wait()
		m.Shutdown()
		coord.Shutdown()
		coord.waitStartupDrain()
	})
	return f
}

func (f *sharedTabStartup) finishLaunch() {
	f.unblock.Do(func() { close(f.release) })
}

type sharedTabPanelResult struct {
	set      string
	err      error
	returned time.Time
}

const sharedTabViewer = "cold-start-viewer"

func (f *sharedTabStartup) attach(ctx context.Context, chat string) <-chan sharedTabPanelResult {
	result := make(chan sharedTabPanelResult, 1)
	f.requests.Go(func() {
		// Claim the view's set before attachment, as the gateway does.
		set, release, err := f.mgr.ClaimPanelTabSet(ctx, chat)
		if err != nil {
			result <- sharedTabPanelResult{set: set, err: err, returned: time.Now()}
			return
		}
		defer release()
		_, err = f.mgr.Live().AttachContext(ctx, set, sharedTabViewer, nil, nil, nil)
		result <- sharedTabPanelResult{set: set, err: err, returned: time.Now()}
	})
	return result
}

type sharedTabToolResult struct {
	result   *tools.ToolResult
	returned time.Time
}

func (f *sharedTabStartup) open(ctx context.Context) <-chan sharedTabToolResult {
	return f.call(ctx, &OpenTabTool{res: newFixedResolver(f.mgr)}, map[string]any{})
}

type sharedTabRegistryTool interface {
	tools.Tool
	ExecuteTool(ctx context.Context, tool tools.Tool, args map[string]any) *tools.ToolResult
}

func (f *sharedTabStartup) call(ctx context.Context, tool sharedTabRegistryTool, args map[string]any) <-chan sharedTabToolResult {
	result := make(chan sharedTabToolResult, 1)
	f.requests.Go(func() {
		out := tool.ExecuteTool(tools.WithAgentID(ctx, "cold-start-agent"), tool, args)
		result <- sharedTabToolResult{result: out, returned: time.Now()}
	})
	return result
}

func (f *sharedTabStartup) mustBeStarting(t *testing.T) {
	t.Helper()
	synctest.Wait()
	select {
	case <-f.starting:
	default:
		t.Fatal("the first operation did not enter the Chrome launcher")
	}
	require.Zero(t, f.mgr.TotalOpenTabs(), "Chrome must be held before any target exists")
}

func sharedTabMustWait[T any](t *testing.T, result <-chan T, operation string) {
	t.Helper()
	synctest.Wait()
	select {
	case got := <-result:
		t.Fatalf("%s returned before Chrome startup was released: %+v", operation, got)
	default:
	}
}

func sharedTabMustReturn[T any](t *testing.T, result <-chan T, operation string) T {
	t.Helper()
	synctest.Wait()
	select {
	case got := <-result:
		return got
	default:
		t.Fatalf("%s still waiting even though Chrome need not finish for it", operation)
		var zero T
		return zero
	}
}

func sharedTabRequireToolSet(t *testing.T, got sharedTabToolResult, want string) map[string]any {
	t.Helper()
	body := decodeToolJSON(t, got.result)
	require.Equal(t, true, body["success"], "browser_open_tab must actually open a tab")
	require.Equal(t, want, body["tab_set"], "browser_open_tab opened in a different tab set than required: %v", body)
	return body
}

func (f *sharedTabStartup) assertViewedTab(t *testing.T, set string, wantCount, wantActive int, page any) {
	t.Helper()
	state, tabs, active, err := f.mgr.ListTabsState(set)
	require.NoError(t, err)
	require.Equal(t, TabStateOpen, state, "the pinned set should contain a live tab")
	require.Len(t, tabs, wantCount)
	require.Equal(t, wantActive, active)
	require.Equal(t, page, tabs[active].URL, "the live panel must show the exact page reached by the tool")

	activeCtx, _, err := f.mgr.activeTargetSnapshot(set)
	require.NoError(t, err)
	view, ok := f.mgr.Live().lookup(set)
	require.True(t, ok, "attachment must have a live view for the pinned set")
	view.mu.Lock()
	bound := view.tabCtx
	_, attached := view.viewers[sharedTabViewer]
	view.mu.Unlock()
	require.True(t, attached, "the viewer must be attached to the pinned set")
	require.Same(t, activeCtx, bound, "the viewer must be bound to the exact active target, not merely its tab-set key")
}

func TestSharedTabStartup_ViewFirstToolOpensInPinnedWorkspaceSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newSharedTabStartup(t, nil)
		view := f.attach(f.ctx, testTranscriptSessionID)
		f.mustBeStarting(t)
		agent := f.open(f.ctx)
		sharedTabMustWait(t, agent, "the agent tool")
		f.finishLaunch()

		panel := <-view
		require.NoError(t, panel.err)
		require.Equal(t, f.mgr.OperatorSessionID(), panel.set, "the view opened the workspace set first")
		body := sharedTabRequireToolSet(t, <-agent, "workspace_operator")
		// The view opened the first tab. The tool explicitly asked to open another.
		f.assertViewedTab(t, panel.set, 2, 1, body["url"])
		require.Equal(t, 2, f.mgr.TotalOpenTabs(), "both tabs must be in the pinned workspace set")
	})
}

func TestSharedTabStartup_AgentFirstViewPinsTheChatSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newSharedTabStartup(t, nil)
		agent := f.open(f.ctx)
		f.mustBeStarting(t)
		view := f.attach(f.ctx, testTranscriptSessionID)
		sharedTabMustWait(t, view, "the view")
		f.finishLaunch()

		body := sharedTabRequireToolSet(t, <-agent, "this_chat_session")
		panel := <-view
		require.NoError(t, panel.err)
		require.Equal(t, testSessionID, panel.set, "the view pinned a different tab set than the agent opened")
		f.assertViewedTab(t, panel.set, 1, 0, body["url"])
		require.Equal(t, 1, f.mgr.TotalOpenTabs(), "watching the chat must not open a workspace start tab")
	})
}

func TestSharedTabStartup_AbortedViewLetsWaitingToolOpenChatSet(t *testing.T) {
	launchErr := errors.New("injected cold Chrome launch failure")
	for _, tc := range []struct {
		name      string
		launchErr error
		wantErr   error
	}{
		{name: "failure", launchErr: launchErr, wantErr: launchErr},
		{name: "cancellation", wantErr: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newSharedTabStartup(t, tc.launchErr)
				caller, cancel := context.WithCancel(f.ctx)
				defer cancel()
				view := f.attach(caller, testTranscriptSessionID)
				f.mustBeStarting(t)
				agent := f.open(f.ctx)
				sharedTabMustWait(t, agent, "the agent tool")

				var failed sharedTabPanelResult
				if tc.launchErr != nil {
					f.finishLaunch()
					failed = <-view
				} else {
					cancel()
					failed = sharedTabMustReturn(t, view, "the canceled view")
					// If the old coordinator still has a Chrome follower, let that
					// launch finish too; the view has already proven it didn't wait.
					f.finishLaunch()
				}
				require.ErrorIs(t, failed.err, tc.wantErr)
				body := sharedTabRequireToolSet(t, <-agent, "this_chat_session")
				later := <-f.attach(f.ctx, testTranscriptSessionID)
				require.NoError(t, later.err)
				require.Equal(t, testSessionID, later.set, "a later view must follow the agent, not the aborted workspace creation")
				f.assertViewedTab(t, later.set, 1, 0, body["url"])
				require.Equal(t, 1, f.mgr.TotalOpenTabs(), "aborted view must not leave a workspace tab behind")
			})
		})
	}
}

func TestSharedTabStartup_WaitingToolHonorsCallerLifetime(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "stop", err: context.Canceled},
		{name: "deadline", err: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newSharedTabStartup(t, nil)
				view := f.attach(f.ctx, testTranscriptSessionID)
				f.mustBeStarting(t)
				var (
					caller context.Context
					cancel context.CancelFunc
				)
				if errors.Is(tc.err, context.Canceled) {
					caller, cancel = context.WithCancel(f.ctx)
				} else {
					// This is the call's supplied budget, not a sleep or a wait in the test.
					caller, cancel = context.WithTimeout(f.ctx, time.Second)
				}
				defer cancel()
				agent := f.open(caller)
				sharedTabMustWait(t, agent, "the agent tool")
				if errors.Is(tc.err, context.Canceled) {
					cancel()
				}
				<-caller.Done()
				got := sharedTabMustReturn(t, agent, "the stopped or expired agent tool")
				require.NotNil(t, got.result)
				require.True(t, got.result.IsError, "the waiting call must not report success: %s", got.result.ForLLM)
				if deadline, ok := caller.Deadline(); ok {
					require.Equal(t, deadline, got.returned, "the wait must not replace or extend the caller's deadline")
				} else {
					require.Contains(t, got.result.ForLLM, tc.err.Error(), "the error must name the caller's stop/deadline")
				}
				sharedTabMustWait(t, view, "the unaffected viewer")
				f.finishLaunch()
				panel := <-view
				require.NoError(t, panel.err, "stopping the agent must not stop the original view")
				require.Equal(t, f.mgr.OperatorSessionID(), panel.set)
				require.Equal(t, 1, f.mgr.TotalOpenTabs(), "only the viewer's tab should have been created")
			})
		})
	}
}

func TestSharedTabStartup_SimultaneousToolAndViewConverge(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newSharedTabStartup(t, nil)
		goTogether := make(chan struct{})
		agent, viewer := make(chan sharedTabToolResult, 1), make(chan sharedTabPanelResult, 1)
		f.requests.Go(func() { <-goTogether; agent <- <-f.open(f.ctx) })
		f.requests.Go(func() { <-goTogether; viewer <- <-f.attach(f.ctx, testTranscriptSessionID) })
		close(goTogether)
		f.mustBeStarting(t)
		sharedTabMustWait(t, agent, "the simultaneous tool")
		sharedTabMustWait(t, viewer, "the simultaneous viewer")
		f.finishLaunch()

		panel := <-viewer
		require.NoError(t, panel.err)
		workspace := f.mgr.OperatorSessionID()
		wantToolSet, otherSet := "this_chat_session", workspace
		if panel.set == workspace {
			wantToolSet, otherSet = "workspace_operator", testSessionID
		} else {
			require.Equal(t, testSessionID, panel.set, "the viewer can only use its chat or the workspace")
		}
		body := sharedTabRequireToolSet(t, <-agent, wantToolSet)
		active, ok := body["active_index"].(float64)
		require.True(t, ok, "the tool must report the tab it opened")
		state, _, _, err := f.mgr.ListTabsState(otherSet)
		require.NoError(t, err)
		require.Equal(t, TabStateNoContext, state, "simultaneous arrivals must not create a second tab set")
		f.assertViewedTab(t, panel.set, f.mgr.TotalOpenTabs(), int(active), body["url"])
	})
}

func TestSharedTabStartup_NonOpeningToolDoesNotDelayView(t *testing.T) {
	for _, refused := range []bool{false, true} {
		name := "list"
		if refused {
			name = "human_control_refusal"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newSharedTabStartup(t, nil)
				res := newFixedResolver(f.mgr)
				var probe sharedTabRegistryTool = &ListTabsTool{res: res}
				args := map[string]any{}
				if refused {
					// The control gate can be set before a target exists.
					require.True(t, f.mgr.Live().TakeControl(testSessionID, "cold-start-human"))
					probe = &NavigateTool{res: res}
					args["action"] = "back"
				}

				started, release := make(chan struct{}), make(chan struct{})
				var unblock, firstScope sync.Once
				finishProbe := func() { unblock.Do(func() { close(release) }) }
				defer finishProbe()
				testsBaseSetWatcher(t, func(_ context.Context, call browserCall) {
					if call.scope.mgr == f.mgr && call.tool == probe.Name() {
						firstScope.Do(func() { close(started); <-release })
					}
				}, nil)
				first := f.call(f.ctx, probe, args)
				synctest.Wait()
				select {
				case <-started:
				default:
					t.Fatal("the non-opening call did not reach scope resolution")
				}
				view := f.attach(f.ctx, testTranscriptSessionID)
				// The viewer must reach Chrome before the earlier non-opening call
				// finishes. The held launcher still makes the probe truly cold.
				f.mustBeStarting(t)
				finishProbe()
				got := sharedTabMustReturn(t, first, "the non-opening tool").result
				require.NotNil(t, got)
				if refused {
					require.False(t, got.IsError, "%s", got.ForLLM)
					require.NotNil(t, got.Deferred, "a human-held tool must defer")
					require.Equal(t, "browser_control", got.Deferred.Gate)
					f.mgr.Live().ReleaseControl(testSessionID, "cold-start-human")
				} else {
					body := decodeToolJSON(t, got)
					require.Equal(t, "no_context", body["state"])
					require.Equal(t, false, body["browser_started"])
				}
				require.Zero(t, f.mgr.TotalOpenTabs(), "the non-opening tool must not create a target")
				f.finishLaunch()
				panel := <-view
				require.NoError(t, panel.err)
				require.Equal(t, f.mgr.OperatorSessionID(), panel.set, "the probe must not redirect the view to the chat set")
				body := sharedTabRequireToolSet(t, <-f.open(f.ctx), "workspace_operator")
				f.assertViewedTab(t, panel.set, 2, 1, body["url"])
				require.Equal(t, 2, f.mgr.TotalOpenTabs(), "the viewer and later tool must not leave a second tab set")
			})
		})
	}
}

func TestSharedTabStartup_WaitingViewHonorsCallerLifetime(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "stop", err: context.Canceled},
		{name: "deadline", err: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newSharedTabStartup(t, nil)
				agent := f.open(f.ctx)
				f.mustBeStarting(t)
				var caller context.Context
				var cancel context.CancelFunc
				if errors.Is(tc.err, context.Canceled) {
					caller, cancel = context.WithCancel(f.ctx)
				} else {
					caller, cancel = context.WithTimeout(f.ctx, time.Second)
				}
				defer cancel()
				view := f.attach(caller, testTranscriptSessionID)
				sharedTabMustWait(t, view, "the view")
				if errors.Is(tc.err, context.Canceled) {
					cancel()
				}
				<-caller.Done()
				got := sharedTabMustReturn(t, view, "the stopped or expired view")
				require.ErrorIs(t, got.err, tc.err)
				if deadline, ok := caller.Deadline(); ok {
					require.Equal(t, deadline, got.returned, "the view must keep the original deadline")
				}
				sharedTabMustWait(t, agent, "the unaffected agent tool")
				f.finishLaunch()
				body := sharedTabRequireToolSet(t, <-agent, "this_chat_session")
				later := <-f.attach(f.ctx, testTranscriptSessionID)
				require.NoError(t, later.err)
				require.Equal(t, testSessionID, later.set)
				f.assertViewedTab(t, later.set, 1, 0, body["url"])
				require.Equal(t, 1, f.mgr.TotalOpenTabs(), "the canceled view must not leave a tab behind")
			})
		})
	}
}

func TestSharedTabStartup_ViewerNeverUsesAnotherChatsOpeningSet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newSharedTabStartup(t, nil)
		agent := f.open(f.ctx)
		f.mustBeStarting(t)
		view := f.attach(f.ctx, "different-chat")
		sharedTabMustWait(t, view, "the other chat's viewer")
		f.finishLaunch()

		body := sharedTabRequireToolSet(t, <-agent, "this_chat_session")
		panel := <-view
		require.NoError(t, panel.err)
		require.Equal(t, f.mgr.OperatorSessionID(), panel.set, "another chat must not inherit the agent's pending tab set")
		_, tabs, active, err := f.mgr.ListTabsState(panel.set)
		require.NoError(t, err)
		require.Len(t, tabs, 1)
		require.Equal(t, 0, active)
		require.NotEqual(t, body["url"], tabs[active].URL, "another chat's viewer must not see the agent's page")
		require.Equal(t, 2, f.mgr.TotalOpenTabs(), "each chat should have reached a distinct target")
	})
}

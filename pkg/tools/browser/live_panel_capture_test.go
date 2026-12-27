package browser

import (
	"context"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/stretchr/testify/require"
)

func newPanelPicture(t *testing.T, lv *LiveView, panel, targetID string) (*CaptureSession, *fakeRelay, CaptureFrameState) {
	t.Helper()
	relay := &fakeRelay{}
	cs, _ := newRecoveryTestSession(t, relay)
	frame, err := cs.BeginFrameTransition(targetID, 800, 600, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !cs.CommitFrameBoundary(frame.Generation, targetID, 123) {
		t.Fatal("fixture boundary rejected")
	}
	if lv.mgr.captures == nil {
		lv.mgr.captures = make(map[string]*CaptureSession)
	}
	lv.mgr.captures[panel] = cs
	return cs, relay, frame
}

func TestLivePanelInputUsesOnlyOwnPicture(t *testing.T) {
	for _, scenario := range []struct {
		name        string
		panelTarget string
		own, other  bool
	}{
		{"own picture", "target-panel", true, false},
		{"foreign picture", "target-operator", true, true},
		{"only foreign capture", "", false, true},
		{"no capture", "", false, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			type tabKey struct{}
			type delivery struct{ tab, text string }
			var deliveries []delivery
			lv := newNavigateTestLiveView(t, func(ctx context.Context, _ time.Duration, actions ...tabAction) error {
				for _, action := range actions {
					params, ok := commandParams[input.InsertTextParams](action)
					if !ok {
						t.Errorf("unexpected Chrome command %T", action)
						continue
					}
					tab, _ := ctx.Value(tabKey{}).(string)
					deliveries = append(deliveries, delivery{tab, params.Text})
				}
				return nil
			})
			other := lv.mgr.OperatorSessionID()
			lv.tabCtx = context.WithValue(lv.tabCtx, tabKey{}, "target-panel")
			lv.mgr.sessions[lv.sessionID] = &sessionEntry{tabs: []*tabEntry{{ctx: lv.tabCtx, targetID: "target-panel"}}}
			lv.mgr.sessions[other] = &sessionEntry{tabs: []*tabEntry{{ctx: context.WithValue(context.Background(), tabKey{}, "target-operator"), targetID: "target-operator"}}}
			if scenario.own {
				newPanelPicture(t, lv, lv.sessionID, scenario.panelTarget)
			}
			if scenario.other {
				newPanelPicture(t, lv, other, "target-operator")
			}
			require.NoError(t, lv.dispatchInput("viewer", LiveInput{Kind: "text", Text: "panel text"}))
			require.Equal(t, []delivery{{"target-panel", "panel text"}}, deliveries, "input must reach only the panel's own tab")
		})
	}
}

func TestLivePanelRecaptureRoutesOnlyOwnCapture(t *testing.T) {
	for _, kind := range []string{"viewport", "tab"} {
		for _, present := range []bool{true, false} {
			name := kind + " missing"
			if present {
				name = kind + " present"
			}
			t.Run(name, func(t *testing.T) {
				lv := newNavigateTestLiveView(t, nil)
				_, own, _ := newPanelPicture(t, lv, lv.sessionID, "target-panel")
				_, foreign, _ := newPanelPicture(t, lv, lv.mgr.OperatorSessionID(), "target-operator")
				if !present {
					delete(lv.mgr.captures, lv.sessionID)
				}
				if kind == "viewport" {
					lv.signalRecapture(800, 600)
				} else {
					lv.signalRecaptureForTabChange(800, 600)
				}
				want := 0
				if present {
					want = 1
				}
				if own.recaptureCount() != want || foreign.recaptureCount() != 0 {
					t.Fatalf("recapture crossed panels: own=%d want=%d foreign=%d", own.recaptureCount(), want, foreign.recaptureCount())
				}
			})
		}
	}
}

func TestLivePanelDeathStopsOnlyOwnCapture(t *testing.T) {
	for _, alive := range []bool{false, true} {
		name := "dead panel"
		if alive {
			name = "tab ended within live panel"
		}
		t.Run(name, func(t *testing.T) {
			lv := newNavigateTestLiveView(t, nil)
			_, own, _ := newPanelPicture(t, lv, lv.sessionID, "target-panel")
			_, foreign, _ := newPanelPicture(t, lv, lv.mgr.OperatorSessionID(), "target-operator")
			if alive {
				lv.mgr.sessions[lv.sessionID] = &sessionEntry{browserCtx: context.Background()}
			}
			watched, cancel := context.WithCancel(context.Background())
			lv.listenCtx = watched
			cancel()
			lv.watchForUnexpectedDeath(watched)
			want := 1
			if alive {
				want = 0
			}
			if own.closeCount() != want || foreign.closeCount() != 0 {
				t.Fatalf("panel death crossed ownership: own=%d want=%d foreign=%d", own.closeCount(), want, foreign.closeCount())
			}
		})
	}
}

// Existing input behavior tests supply one fixed, independently installed
// picture. Replacing the current capture later does not update this proof.
func installInputTestPicture(t *testing.T, lv *LiveView) CaptureFrameState {
	t.Helper()
	if lv.mgr == nil {
		lv.mgr = newCaptureTestManager(t)
	}
	lv.mgr.sessions[lv.sessionID] = &sessionEntry{tabs: []*tabEntry{{ctx: lv.tabCtx, targetID: "input-fixture-target"}}}
	_, _, frame := newPanelPicture(t, lv, lv.sessionID, "input-fixture-target")
	return frame
}

// Older fixtures still install a picture for their media or lifecycle setup.
// That picture does not supply an input identity.
func inputWithTestPicture(_ CaptureFrameState, in LiveInput) LiveInput {
	return in
}

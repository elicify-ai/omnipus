package browser

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
)

// Both Back and ordinary input reach Chrome while the picture is unavailable.
func TestLiveInputBackWorksWithoutReadyPicture(t *testing.T) {
	for _, scenario := range []string{"missing", "stale", "pending"} {
		t.Run(scenario, func(t *testing.T) {
			var methods []string
			executor := liveInputExecutor(func(_ context.Context, method string, params, result any) error {
				methods = append(methods, method)
				switch method {
				case "Page.getNavigationHistory":
					r := fixtureValue[*page.GetNavigationHistoryResult](result)
					r.CurrentIndex = 1
					r.Entries = []*page.NavigationEntry{{ID: 17}, {ID: 23}}
				case "Page.navigateToHistoryEntry":
					if id := fixtureValue[page.NavigateToHistoryEntryParams](params).EntryID; id != 17 {
						t.Fatalf("Back chose entry %d, want 17", id)
					}
				case "Input.insertText":
					if got := fixtureValue[input.InsertTextParams](params).Text; got != "after Back" {
						t.Fatalf("Chrome received text %q, want after Back", got)
					}
				default:
					t.Fatalf("unexpected command %s", method)
				}
				return nil
			})
			lv := newNavigateTestLiveView(t, func(ctx context.Context, _ time.Duration, actions ...tabAction) error {
				for _, action := range actions {
					if err := action.Do(ctx, executor); err != nil {
						return err
					}
				}
				return nil
			})
			lv.mgr.cfg.TakeControlEnabled = true
			lv.viewers["viewer"] = struct{}{}
			reg := &LiveViewRegistry{mgr: lv.mgr, views: map[string]*LiveView{lv.sessionID: lv}}
			if scenario == "missing" {
				lv.mgr.sessions[lv.sessionID] = &sessionEntry{tabs: []*tabEntry{{ctx: lv.tabCtx, targetID: "input-fixture-target"}}}
			} else {
				installInputTestPicture(t, lv)
				cs := lv.mgr.CaptureSessionForPanel(lv.sessionID)
				if scenario == "stale" {
					cs.Stop()
				} else if _, err := cs.BeginFrameTransition("input-fixture-target", 900, 600, 1); err != nil {
					t.Fatal(err)
				}
			}
			if err := reg.InputContext(context.Background(), lv.sessionID, "viewer", LiveInput{Kind: "navigate_back"}); err != nil {
				t.Fatalf("Back blocked by %s picture: %v", scenario, err)
			}
			if want := []string{"Page.getNavigationHistory", "Page.navigateToHistoryEntry"}; !reflect.DeepEqual(methods, want) {
				t.Fatalf("Back commands %v, want %v", methods, want)
			}
			in := LiveInput{Kind: "text", Text: "after Back"}
			if err := reg.InputContext(context.Background(), lv.sessionID, "viewer", in); err != nil {
				t.Fatalf("ordinary input refused without a current picture: %v", err)
			}
			if want := []string{"Page.getNavigationHistory", "Page.navigateToHistoryEntry", "Input.insertText"}; !reflect.DeepEqual(methods, want) {
				t.Fatalf("Back and text commands %v, want %v", methods, want)
			}
		})
	}
}

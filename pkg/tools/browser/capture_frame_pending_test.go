package browser

import "testing"

// A transition may reserve a target before its layout has been measured.
// A packet boundary alone cannot make that unmeasured video ready.
func TestCaptureFramePendingGeometryCannotPublishPicture(t *testing.T) {
	var frames captureFrameTracker
	pending, err := frames.begin(captureFrameGeometry{TargetID: "page-a", Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	if frames.commit(pending.Generation, "page-a", 123) {
		t.Error("unmeasured layout accepted a video boundary")
	}
	if got := frames.snapshot(); got != pending || got.Ready {
		t.Errorf("unmeasured layout changed its pending proof: got %+v want %+v", got, pending)
	}
	// One CSS pixel is the protocol's minimum valid measured dimension.
	measured, err := frames.begin(captureFrameGeometry{TargetID: "page-a", Width: 1, Height: 1, Scale: 1})
	if err != nil || measured.Generation != pending.Generation+1 {
		t.Fatalf("measured layout did not replace pending generation: %+v err=%v", measured, err)
	}
	if !frames.commit(measured.Generation, "page-a", 124) {
		t.Fatal("minimum measured layout rejected its matching boundary")
	}
	if got := frames.snapshot(); !got.Ready || got.Generation != measured.Generation || got.Timestamp != 124 {
		t.Fatalf("matching boundary did not publish the measured picture: %+v", got)
	}
}

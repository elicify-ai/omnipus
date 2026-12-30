package agent

import "testing"

// #2305 §3 and FR-015: a continuation of a real running task asks in
// the task's chat and does not execute the tool without a person's Yes.
func TestTrain3Fix1_SteeringContinuationOfRunningTaskAsksInRunChat(t *testing.T) {
	train3RunningTaskContinuation2305(t)
}

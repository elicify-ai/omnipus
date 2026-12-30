package cron

import (
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/joborigin"
)

// A schedule stores its creator, preserves origin on a state-only write,
// and persists the new origin on an instruction write.
func TestCronProvenance_AddStoresAndUpdateReplaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "jobs.json")
	cs := NewCronService(path)
	every := int64(60_000)
	created, err := cs.AddJobFull(JobSpec{
		Name: "p", Schedule: CronSchedule{Kind: "every", EveryMS: &every}, Message: "m", AgentID: "dev",
		Provenance: joborigin.Web,
	})
	if err != nil {
		t.Fatalf("AddJobFull: %v", err)
	}
	got, ok := cs.GetJob(created.ID)
	if !ok || got.Provenance != joborigin.Web {
		t.Fatalf("created provenance = %v (found %t), want web", got.Provenance, ok)
	}

	// A status-only edit supplies no origin and preserves the saved value.
	edit := got
	edit.Enabled = !got.Enabled
	edit.Provenance = ""
	if err := cs.UpdateJob(&edit); err != nil {
		t.Fatalf("UpdateJob (no provenance): %v", err)
	}
	got, _ = cs.GetJob(created.ID)
	if got.Enabled != edit.Enabled {
		t.Fatalf("instrument: the enabled change did not apply, enabled = %t", got.Enabled)
	}
	if got.Provenance != joborigin.Web {
		t.Fatalf("UpdateJob with empty provenance changed it to %v, want unchanged web", got.Provenance)
	}

	// An instruction change replaces the origin.
	agentEdit := got
	agentEdit.Payload.Message = "changed by an agent"
	agentEdit.Provenance = joborigin.Connector("telegram")
	if err := cs.UpdateJob(&agentEdit); err != nil {
		t.Fatalf("UpdateJob (replace origin): %v", err)
	}
	want := joborigin.Connector("telegram")
	got, _ = cs.GetJob(created.ID)
	if got.Provenance != want {
		t.Fatalf("UpdateJob stored %v, want the instruction writer %v", got.Provenance, want)
	}
	reloaded, ok := NewCronService(path).GetJob(created.ID)
	if !ok || reloaded.Provenance != want {
		t.Fatalf("persisted provenance = %v (found %t), want %v", reloaded.Provenance, ok, want)
	}
}

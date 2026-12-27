package scripts_test

import (
	"slices"
	"testing"
)

func TestReleaseCandidatesLeaveBranchTagsToEdge(t *testing.T) {
	workflow := readWorkflow(t, "publish")
	// The shared publisher defaults to writing branch tags even on release candidates.
	if got := workflow.Get("jobs.image.with.publish-branch-tags-on-prerelease"); got != false {
		t.Fatalf("publisher must disable branch tags for release candidates, got %v", got)
	}
}

func TestPublishManualDispatchRestrictedToMain(t *testing.T) {
	workflow := readWorkflow(t, "publish")
	const wantGuard = "github.event_name != 'workflow_dispatch' || github.ref == 'refs/heads/main'"

	jobs := workflow.MapKeys("jobs")
	if len(jobs) == 0 {
		t.Fatal("publish workflow must define at least one job")
	}
	slices.Sort(jobs)
	for _, jobID := range jobs {
		if got := workflow.String("jobs." + jobID + ".if"); got != wantGuard {
			t.Errorf("jobs.%s.if = %q, want %q", jobID, got, wantGuard)
		}
	}
}

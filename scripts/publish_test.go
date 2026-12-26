package scripts_test

import (
	"testing"

	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
)

func TestReleaseCandidatesLeaveBranchTagsToEdge(t *testing.T) {
	workflow := koanf.New(".")
	if err := workflow.Load(file.Provider("../.github/workflows/publish.yml"), yaml.Parser()); err != nil {
		t.Fatal(err)
	}
	// The shared publisher defaults to writing branch tags even on release candidates.
	if got := workflow.Get("jobs.image.with.publish-branch-tags-on-prerelease"); got != false {
		t.Fatalf("publisher must disable branch tags for release candidates, got %v", got)
	}
}

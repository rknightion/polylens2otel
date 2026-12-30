package scripts_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
)

func readWorkflow(t *testing.T, name string) *koanf.Koanf {
	t.Helper()
	workflow := koanf.New(".")
	path := filepath.Join("..", ".github", "workflows", name+".yml")
	if err := workflow.Load(file.Provider(path), yaml.Parser()); err != nil {
		t.Fatalf("read workflow %s: %v", name, err)
	}
	return workflow
}

func TestWorkflowToolchain(t *testing.T) {
	for _, job := range []struct{ workflow, id string }{{"ci", "grafana"}, {"helm", "lint-template"}} {
		t.Run(job.id, func(t *testing.T) {
			workflow := readWorkflow(t, job.workflow)
			steps := workflow.Slices("jobs." + job.id + ".steps")
			for _, step := range steps {
				if strings.HasPrefix(step.String("uses"), "actions/setup-go@") && step.String("with.go-version-file") == "go.mod" {
					return
				}
			}
			t.Errorf("%s must select Go from go.mod", job.id)
		})
	}
}

func TestRequiredPRChecks(t *testing.T) {
	ci := readWorkflow(t, "ci")
	if !slices.Contains(ci.Strings("jobs.ci-success.needs"), "helm") {
		t.Errorf("ci-success does not wait for helm")
	}
	meta := readWorkflow(t, "pr-metadata")
	if !slices.Contains(meta.Strings("jobs.pr-metadata-success.needs"), "pr-metadata") {
		t.Errorf("pr-metadata-success does not wait for pr-metadata")
	}
	for _, input := range []string{"check-privacy", "check-actionlint", "check-zizmor", "check-dependency-review"} {
		if !meta.Bool("jobs.pr-metadata.with." + input) {
			t.Errorf("pr-metadata does not enable %s", input)
		}
	}
}

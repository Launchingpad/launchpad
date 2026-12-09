package api

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	openapi "devops/api"
)

// Every entityType a non-test Go file gives an event is in the Event.entityType
// enum of openapi.yaml (LAUN-357: project_member was missing).
func TestOpenAPIEventEntityTypesListed(t *testing.T) {
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					Enum []string `yaml:"enum"`
				} `yaml:"properties"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(openapi.OpenAPI, &doc); err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, v := range doc.Components.Schemas["Event"].Properties["entityType"].Enum {
		listed[v] = true
	}
	if len(listed) == 0 {
		t.Fatal("Event.entityType enum not found")
	}
	re := regexp.MustCompile(`EntityType:\s*"([a-z_]+)"`)
	err := filepath.WalkDir("..", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range re.FindAllSubmatch(b, -1) {
			if !listed[string(m[1])] {
				t.Errorf("%s emits entityType %q, which is not in the Event.entityType enum of openapi.yaml", path, m[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

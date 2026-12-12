package validation

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAuditDeprecationGuidance(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "api.yml")
	spec := `openapi: 3.0.0
info: {title: Example, version: "1"}
paths:
  /old:
    get:
      operationId: getOld
      deprecated: true
      description: Returns a list of users.
      responses:
        "200": {description: ok}
    post:
      operationId: createOld
      deprecated: true
      description: Use createUser instead.
      responses:
        "201": {description: ok}
components:
  schemas:
    Example:
      type: object
      properties:
        active: {type: string}
        oldId: {$ref: "#/components/schemas/Id", deprecated: true}
        aliasId: {$ref: "#/components/schemas/Id", deprecated: true, description: "Use id instead."}
        alias: {type: string, deprecated: true, description: "Deprecated alias of name."}
        obsolete: {type: string, deprecated: true, description: "No replacement."}
        entries:
          type: array
          items:
            type: object
            properties:
              legacy: {type: string, deprecated: true}
    Id: {type: string}
`
	if err := os.WriteFile(path, []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	doc, err := loadAPISpec(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name               string
		strict, deprecated bool
		want               int
	}{
		{"advisory", false, false, 3},
		{"strict", true, false, 3},
		{"deprecated construct", false, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := &AuditResult{}
			auditAPISpec(path, dir, AuditOptions{RootDir: dir, Strict: tc.strict, Warn: true},
				make(map[string]bool), result, make(map[string][]schemaLocation), "", doc, tc.deprecated)
			findings := result.Advisory
			if tc.strict {
				findings = result.Blocking
			}
			var messages []string
			for _, finding := range findings {
				if finding.RuleNumber == 50 {
					messages = append(messages, finding.Message)
				}
			}
			if len(messages) != tc.want {
				t.Fatalf("got %v, want %d deprecation findings", messages, tc.want)
			}
			if tc.want > 0 {
				for _, target := range []string{"GET /old", "Example.entries.items.legacy", "Example.oldId"} {
					if !strings.Contains(strings.Join(messages, "\n"), target) {
						t.Errorf("missing %q in %v", target, messages)
					}
				}
			}
		})
	}
}

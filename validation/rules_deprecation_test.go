package validation

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAuditDeprecationGuidance(t *testing.T) {
	root := t.TempDir()
	write := func(version string, deprecated bool, spec string) {
		t.Helper()
		dir := filepath.Join(root, "schemas", "constructs", version, "example")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		header := fmt.Sprintf("openapi: 3.0.0\ninfo: {title: Example, version: %s, x-deprecated: %t}\n", version, deprecated)
		if err := os.WriteFile(filepath.Join(dir, "api.yml"), []byte(header+spec), 0o644); err != nil {
			t.Fatal(err)
		}
		entity := "type: object\nproperties:\n  legacy: {type: string, deprecated: true}\n"
		if err := os.WriteFile(filepath.Join(dir, "example.yaml"), []byte(entity), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const old = `paths:
  /old:
    get:
      operationId: getOld
      deprecated: true
      description: Returns the settings to use for this account.
      responses:
        200:
          description: ok
          content:
            application/json:
              schema:
                type: object
                properties:
                  diagnosticId: {$ref: "#/components/schemas/Id", deprecated: true}
              example: {properties: {exampleOnly: {deprecated: true}}}
        "400": {$ref: "#/components/responses/Error"}
    post:
      operationId: createOld
      deprecated: true
      description: Use createUser instead.
      requestBody:
        content:
          application/xml:
            schema: {type: object, properties: {input: {type: string, deprecated: true}}}
      responses:
        "201": {description: ok}
        "400": {$ref: "#/components/responses/Error"}
    put:
      operationId: updateOld
      deprecated: true
      description: Will be removed on 2027-01-01.
      requestBody: {$ref: "#/components/requestBodies/Update"}
      responses:
        "204": {description: ok}
components:
  requestBodies:
    Update:
      content:
        application/json:
          schema: {type: object, properties: {update: {type: string, deprecated: true}}}
  responses:
    Error:
      description: error
      content:
        application/json:
          schema: {type: object, properties: {message: {type: string, deprecated: true}}}
  schemas:
    Example:
      type: object
      properties:
        active: {type: string}
        oldId: {$ref: "#/components/schemas/Id", deprecated: true}
        aliasId: {$ref: "#/components/schemas/Id", deprecated: true, description: "Use id instead."}
        alias: {type: string, deprecated: true, description: "Deprecated alias of name."}
        obsolete: {type: string, deprecated: true, description: "No replacement."}
        name: {type: string, deprecated: true, description: "Deprecated in favor of displayName."}
        edgeAnimation: {type: string, deprecated: true, description: "The animation to use for the edge."}
        entries:
          type: array
          items:
            type: object
            properties:
              legacy: {type: string, deprecated: true}
    Id: {type: string}
`
	write("v1beta1", true, old)
	write("v1beta2", false, old)
	write("v1beta3", false, `paths:
  /new:
    get:
      operationId: getNew
      deprecated: true
      description: Returns the entries users prefer most.
      responses:
        "200": {description: ok}
`)

	const older = "schemas/constructs/v1beta2/example/"
	const latest = "schemas/constructs/v1beta3/example/"
	want := []string{
		older + "api.yml GET /old",
		older + "api.yml GET /old.responses.200.content.application/json.diagnosticId",
		older + "api.yml POST /old.requestBody.content.application/xml.input",
		older + "api.yml components.requestBodies.Update.content.application/json.update",
		older + "api.yml components.responses.Error.content.application/json.message",
		older + "api.yml Example.oldId",
		older + "api.yml Example.edgeAnimation",
		older + "api.yml Example.entries.items.legacy",
		older + "example.yaml example.yaml.legacy",
		latest + "api.yml GET /new",
		latest + "example.yaml example.yaml.legacy",
	}
	slices.Sort(want)
	for _, tc := range []struct {
		name     string
		strict   bool
		severity Severity
	}{
		{"advisory", false, SeverityAdvisory},
		{"strict", true, SeverityBlocking},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := Audit(AuditOptions{RootDir: root, Warn: true, Strict: tc.strict})
			var got []string
			for _, v := range append(result.Blocking, result.Advisory...) {
				if v.RuleNumber != 50 {
					continue
				}
				if v.Severity != tc.severity {
					t.Errorf("%s: got severity %v, want %v", v, v.Severity, tc.severity)
				}
				target, _, _ := strings.Cut(v.Message, " is deprecated.")
				got = append(got, v.File+" "+target)
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("Rule 50 findings:\n%v\nwant:\n%v", got, want)
			}
		})
	}
}

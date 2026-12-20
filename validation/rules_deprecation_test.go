package validation

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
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
      description: |
        Use for
        display only.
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
    Alias: {$ref: "#/components/responses/Error"}
    Error:
      description: error
      content:
        application/json:
          schema: {type: object, properties: {message: {type: string, deprecated: true}}}
  schemas:
    Alias: {$ref: "#/components/schemas/Example/properties/entries/items"}
    Example:
      type: object
      not: {properties: {excluded: {type: string, deprecated: true}}}
      properties:
        active: {type: string}
        oldId: {$ref: "#/components/schemas/Id", deprecated: true}
        aliasId: {$ref: "#/components/schemas/Id", deprecated: true, description: "Use id instead."}
        alias: {type: string, deprecated: true, description: "Deprecated alias of name."}
        obsolete: {type: string, deprecated: true, description: "No replacement."}
        name: {type: string, deprecated: true, description: "Deprecated in favor of displayName."}
        edgeAnimation: {type: string, deprecated: true, description: "The animation to use for the edge."}
        status: {type: string, deprecated: true, description: "Status superseded by a content edit."}
        route: {type: string, deprecated: true, description: "Use GET /api/schedules instead."}
        entries:
          type: array
          items:
            type: object
            properties:
              legacy:
                type: string
                deprecated: true
                description: |
                  Use for
                  display only.
    Id: {type: string}
`
	write("v1beta1", true, old)
	write("v1beta2", false, old)
	write("v1beta3", false, `paths:
  /new:
    get:
      operationId: getNew
      deprecated: true
      description: Returns an alias of the current user.
      responses:
        "200": {description: ok}
  /external:
    $ref: "./operations.yml#/paths/~1external"
  /alias:
    $ref: "./operations.yml#/paths/~1external"
  /whole:
    $ref: "./nested/item.yml"
components:
  schemas:
    Row: {$ref: "./types.yml#/components/schemas/Row"}
    RowAlias: {$ref: "./types.yml#/components/schemas/Row"}
`)

	const older = "schemas/constructs/v1beta2/example/"
	const latest = "schemas/constructs/v1beta3/example/"
	for file, contents := range map[string]string{
		"operations.yml": `paths:
 /external:
  parameters:
    - name: filter
      in: query
      schema: {type: object, properties: {oldFilter: {type: string, deprecated: true}}}
  get:
    operationId: listExamples
    responses:
      "200":
        description: ok
        content:
          application/json:
            schema: {type: object, properties: {inline: {type: string, deprecated: true}}}
`,
		"nested/item.yml": `get:
  operationId: getWhole
  deprecated: true
  description: The cached value is removed on logout.
  responses:
    "200": {$ref: "../response.yml"}
`,
		"response.yml": `description: ok
content:
  application/json:
    schema: {type: object, properties: {whole: {type: string, deprecated: true}}}
`,
		"types.yml": "components: {schemas: {Row: {type: object, properties: {field: {type: string, deprecated: true}}}}}",
		"types.yaml": `$defs:
  Bar:
    properties: {legacy: {deprecated: true}}
definitions:
  Foo:
    properties: {old: {deprecated: true}}
    not: {properties: {excluded: {deprecated: true}}}
    example: {properties: {sample: {deprecated: true}}}
`,
		"example_template.yaml": "properties: {sample: {deprecated: true}}",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, latest, file)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, latest, file), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		older + "api.yml GET /old",
		older + "api.yml GET /old.responses.200.content.application/json.diagnosticId",
		older + "api.yml POST /old.requestBody.content.application/xml.input",
		older + "api.yml components.requestBodies.Update.content.application/json.update",
		older + "api.yml components.responses.Error.content.application/json.message",
		older + "api.yml Example.oldId",
		older + "api.yml Example.edgeAnimation",
		older + "api.yml Example.status",
		older + "api.yml Example.entries.items.legacy",
		older + "example.yaml example.yaml.legacy",
		latest + "api.yml GET /new",
		latest + "operations.yml GET /external.responses.200.content.application/json.inline",
		latest + "operations.yml /external.parameters[0].oldFilter",
		latest + "nested/item.yml GET /whole",
		latest + "response.yml response.yml.content.application/json.whole",
		latest + "types.yml Row.field",
		latest + "types.yaml types.yaml.$defs.Bar.legacy",
		latest + "types.yaml types.yaml.definitions.Foo.old",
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
				if v.RuleNumber != 54 {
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
				t.Errorf("Rule 54 findings:\n%v\nwant:\n%v", got, want)
			}
		})
	}
}

func TestRule54MigrationCue(t *testing.T) {
	for _, description := range []string{
		"Deprecated snake_case alias of `pageSize`.",
		"Deprecated. Use getUser.",
		"Deprecated. Use\ngetUser.",
		"Prefer displayName.",
		"Will be removed\non\n2027-01-01.",
		"Removal in v2.",
		"For diagnostics, use TRACE /api/status instead.",
		"Use `GET /api/schedules` instead.",
		"Deprecated duplicate of id kept for legacy consumers.",
	} {
		if !hasMigrationCue(description) {
			t.Errorf("missing guidance in %q", description)
		}
	}
	for _, description := range []string{"An alias of the original", "A duplicate of the message", "Reply replaced by a later edit",
		"The cached value is removed on logout.", "Use for display only.", "Use for\ndisplay only.",
		"The value to use for this account."} {
		if hasMigrationCue(description) {
			t.Errorf("unexpected guidance in %q", description)
		}
	}
}

func TestRule54TemplateEntity(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tenant_email_template")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tenant_email_template.yaml"), []byte("properties: {textBody: {deprecated: true}}"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := checkRule54("api.yml", &openapi3.T{}, AuditOptions{RootDir: dir})
	if len(got) != 1 || !strings.Contains(got[0].Message, "textBody") {
		t.Fatalf("expected a deprecated template entity property, got %v", got)
	}
}

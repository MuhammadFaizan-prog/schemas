package validation

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// Rule 50 checks for a migration cue, not whether a named replacement exists.
var migrationCue = regexp.MustCompile(`(?i)\b(?:no replacement\b|` +
	`(?:use|prefer|migrate to|switch to|replaced by|replace with|alias of|duplicate of|` +
	`superseded by|renamed to|removed in|removal in)\s+[^[:space:].,;:]+)`)

func deprecationFinding(filePath, target string, opts AuditOptions) Violation {
	return Violation{File: filePath, RuleNumber: 50, Severity: classifyDesignIssue(opts),
		Message: fmt.Sprintf("%s is deprecated. Describe the replacement, migration path, or removal timeline, or state that there is no replacement.", target)}
}

func checkRule50(filePath string, raw map[string]any, doc *openapi3.T, opts AuditOptions) []Violation {
	var out []Violation
	schemas, _ := getNestedMap(raw, "components", "schemas")
	for name, def := range schemas {
		schema, _ := def.(map[string]any)
		out = append(out, deprecatedProperties(filePath, name, schema, opts)...)
	}
	if doc == nil || doc.Paths == nil {
		return out
	}
	for path, item := range doc.Paths.Map() {
		if item == nil {
			continue
		}
		for method, op := range item.Operations() {
			if op.Deprecated && !migrationCue.MatchString(op.Description) {
				out = append(out, deprecationFinding(filePath, strings.ToUpper(method)+" "+path, opts))
			}
		}
	}
	return out
}

// Read the declarations directly because resolving a $ref drops its siblings,
// including deprecated and description. Do not follow references into other schemas.
func deprecatedProperties(filePath, scope string, schema map[string]any, opts AuditOptions) []Violation {
	var out []Violation
	props, _ := schema["properties"].(map[string]any)
	for name, def := range props {
		prop, _ := def.(map[string]any)
		target := scope + "." + name
		description, _ := prop["description"].(string)
		if prop["deprecated"] == true && !migrationCue.MatchString(description) {
			out = append(out, deprecationFinding(filePath, target, opts))
		}
		out = append(out, deprecatedProperties(filePath, target, prop, opts)...)
	}
	for _, key := range []string{"items", "additionalProperties"} {
		if child, ok := schema[key].(map[string]any); ok {
			out = append(out, deprecatedProperties(filePath, scope+"."+key, child, opts)...)
		}
	}
	for _, key := range []string{"allOf", "anyOf", "oneOf"} {
		parts, _ := schema[key].([]any)
		for i, part := range parts {
			child, _ := part.(map[string]any)
			target := fmt.Sprintf("%s.%s[%d]", scope, key, i)
			out = append(out, deprecatedProperties(filePath, target, child, opts)...)
		}
	}
	return out
}

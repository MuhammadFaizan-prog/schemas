package validation

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// Rule 50 checks for a migration cue, not whether a named replacement exists.
var migrationCue = regexp.MustCompile(`(?i)\b(?:no replacement\b|` +
	`(?:use|prefer)\s+\S+\s+instead\b|` +
	`(?:migrate to|switch to|replaced by|replace with|alias of|duplicate of|` +
	`superseded by|renamed to|in favou?r of|(?:removed|removal) (?:in|on))\s+[^[:space:].,;:]+)`)

func deprecationFinding(filePath, target string, opts AuditOptions) Violation {
	return Violation{File: filePath, RuleNumber: 50, Severity: classifyDesignIssue(opts),
		Message: fmt.Sprintf("%s is deprecated. Describe the replacement, migration path, or removal timeline, or state that there is no replacement.", target)}
}

func checkRule50(filePath string, doc *openapi3.T, opts AuditOptions) []Violation {
	var out []Violation
	apiPath := filepath.Join(opts.RootDir, filePath)
	for _, path := range entitySchemaFiles(filepath.Dir(apiPath)) {
		entity, _ := loadYAMLDoc(path)
		out = append(out, deprecatedProperties(relativeToRoot(path, opts.RootDir), filepath.Base(path), entity, opts)...)
	}

	visit := func(scope string, schema map[string]any) {
		out = append(out, deprecatedProperties(filePath, scope, schema, opts)...)
	}
	raw, _ := loadAPISpecRaw(apiPath)
	components, _ := getNestedMap(raw, "components")
	schemas, _ := getNestedMap(components, "schemas")
	for name, def := range schemas {
		schema, _ := def.(map[string]any)
		visit(name, schema)
	}
	walkContentSchemas("components", components, visit)
	if doc.Paths == nil {
		return out
	}
	for path, item := range doc.Paths.Map() {
		if item == nil {
			continue
		}
		rawItem, _ := getNestedMap(raw, "paths", path)
		walkContentSchemas(path, rawItem, visit)
		for method, op := range item.Operations() {
			target := method + " " + path
			if op.Deprecated && !migrationCue.MatchString(op.Description) {
				out = append(out, deprecationFinding(filePath, target, opts))
			}
			walkContentSchemas(target, rawItem[strings.ToLower(method)], visit)
		}
	}
	return out
}

func walkContentSchemas(scope string, node any, visit func(string, map[string]any)) {
	obj, _ := node.(map[string]any)
	if schema, ok := obj["schema"].(map[string]any); ok {
		visit(scope, schema)
	}
	if body, ok := obj["requestBody"]; ok {
		walkContentSchemas(scope+".requestBody", body, visit)
	}
	for _, key := range []string{"requestBodies", "responses", "content", "parameters", "headers", "encoding"} {
		switch children := obj[key].(type) {
		case map[string]any:
			for name, child := range children {
				walkContentSchemas(scope+"."+key+"."+name, child, visit)
			}
		case map[any]any:
			for name, child := range children {
				walkContentSchemas(fmt.Sprintf("%s.%s.%v", scope, key, name), child, visit)
			}
		case []any:
			for i, child := range children {
				walkContentSchemas(fmt.Sprintf("%s.%s[%d]", scope, key, i), child, visit)
			}
		}
	}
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
	for _, key := range []string{"items", "additionalProperties", "not"} {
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

package validation

import (
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// Rule 54 checks for a migration cue, not whether a named replacement exists.
var migrationCue = regexp.MustCompile(`(?i)\b(?:no replacement\b|` +
	`(?:use|prefer)\s+(?:\S+|\x60?(?:get|post|put|patch|delete|head|options|trace)\s+/\S+)\s+instead\b|` +
	`(?:migrate to|switch to|replace with|renamed to|in favou?r of|(?:removed|removal) (?:in|on)|` +
	`deprecated[.:,]?\s+(?:(?:snake_case )?alias of|duplicate of|replaced by|superseded by))\s+[^[:space:].,;:]+)`)

func deprecationFinding(filePath, target string, opts AuditOptions) Violation {
	return Violation{File: filePath, RuleNumber: 54, Severity: classifyDesignIssue(opts),
		Message: fmt.Sprintf("%s is deprecated. Describe the replacement, migration path, or removal timeline, or state that there is no replacement.", target)}
}

func checkRule54(filePath string, doc *openapi3.T, opts AuditOptions) []Violation {
	var out []Violation
	apiPath := filepath.Join(opts.RootDir, filePath)
	dir := filepath.Dir(apiPath)
	visit := func(file string) func(string, map[string]any) {
		return func(scope string, schema map[string]any) {
			out = append(out, deprecatedProperties(file, scope, schema, opts)...)
		}
	}
	checkComponents := func(file string, raw map[string]any) {
		components, _ := getNestedMap(raw, "components")
		schemas, _ := getNestedMap(components, "schemas")
		for name, def := range schemas {
			schema, _ := def.(map[string]any)
			visit(file)(name, schema)
		}
		walkContentSchemas("components", components, visit(file))
	}
	// A construct like tenant_email_template has its own schema even
	// though its filename also matches the example template suffix.
	files := entitySchemaFiles(dir)
	if strings.Contains(filepath.Base(dir), "_template") {
		files = append(files, filepath.Join(dir, filepath.Base(dir)+".yaml"))
	}
	for _, path := range files {
		entity, err := loadYAMLDoc(path)
		if err != nil {
			continue
		}
		file := relativeToRoot(path, opts.RootDir)
		visit(file)(filepath.Base(path), entity)
		checkComponents(file, entity)
	}
	raw, _ := loadAPISpecRaw(apiPath)
	checkComponents(filePath, raw)
	if doc == nil || doc.Paths == nil {
		return out
	}
	checked := make(map[string]bool)
	paths := doc.Paths.Map()
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		item := paths[path]
		if item == nil {
			continue
		}
		rawItem, _ := getNestedMap(raw, "paths", path)
		source := filePath
		// Bundled path items may live in a sibling operations file. Read
		// that local declaration once, preserving annotations beside $ref.
		if ref, ok := rawItem["$ref"].(string); ok {
			name, pointer, found := strings.Cut(ref, "#/")
			name = strings.TrimPrefix(name, "./")
			if found && filepath.IsLocal(name) && filepath.Base(name) == name {
				key := name + "#/" + pointer
				if checked[key] {
					continue
				}
				checked[key] = true
				file := filepath.Join(dir, name)
				operations, _ := loadYAMLDoc(file)
				rawItem, _ = getNestedMap(operations, strings.Split(pointer, "/")...)
				source = relativeToRoot(file, opts.RootDir)
			}
		}
		walkContentSchemas(path, rawItem, visit(source))
		for method, op := range item.Operations() {
			target := method + " " + path
			if op.Deprecated && !migrationCue.MatchString(op.Description) {
				out = append(out, deprecationFinding(source, target, opts))
			}
			walkContentSchemas(target, rawItem[strings.ToLower(method)], visit(source))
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

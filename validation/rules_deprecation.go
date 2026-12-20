package validation

import (
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// Rule 54 checks for a migration cue, not whether a named replacement exists.
var replacementTarget = `(?:\x60?(?:` + strings.Join(httpMethods, "|") + `)\s+/\S+|\x60?[\w/][\w./{}-]*\x60?)`
var migrationCue = regexp.MustCompile(`(?im)(?:^|[.!?:;]|\bdeprecated\s+)\s*(?:use|prefer)\s+` + replacementTarget + `(?:[.!;]?\s*$|[.!;]\s)|` +
	`\b(?:no replacement\b|(?:use|prefer)\s+` + replacementTarget + `\s+instead\b|` +
	`(?:removed|removal)\s+(?:in|on)\s+(?:version\s+)?(?:v\d+(?:alpha\d+|beta\d+)?|\d+(?:\.\d+)+|\d{4}(?:-\d\d-\d\d)?)\b|` +
	`(?:migrate\s+to|switch\s+to|replace\s+with|renamed\s+to|in\s+favou?r\s+of|` +
	`deprecated[.:,]?\s+(?:(?:snake_case\s+)?alias\s+of|duplicate\s+of|replaced\s+by|superseded\s+by))\s+[^[:space:].,;:]+)`)

func deprecationFinding(filePath, target string, opts AuditOptions) Violation {
	return Violation{File: filePath, RuleNumber: 54, Severity: classifyDesignIssue(opts),
		Message: fmt.Sprintf("%s is deprecated. Describe the replacement, migration path, or removal timeline, or state that there is no replacement.", target)}
}

type deprecationAudit struct {
	opts AuditOptions
	root *os.Root
	dir  string
	docs map[string]map[string]any
	seen map[reflect.Value]bool
	out  []Violation
}

func (a *deprecationAudit) load(name string) map[string]any {
	if doc, ok := a.docs[name]; ok {
		return doc
	}
	data, err := a.root.ReadFile(name)
	if err != nil {
		return nil
	}
	raw, _ := decodeYAMLValue(data)
	doc, _ := raw.(map[string]any)
	a.docs[name] = doc
	return doc
}

func (a *deprecationAudit) resolve(file, ref string) (string, map[string]any, string) {
	u, err := url.Parse(ref)
	if err != nil || u.Scheme != "" || u.Host != "" || strings.HasPrefix(u.Path, "/") || strings.Contains(u.Path, "\\") {
		return "", nil, ""
	}
	if u.Path != "" {
		file = filepath.Join(filepath.Dir(file), filepath.FromSlash(u.Path))
	}
	target, _ := referenceFragmentTarget(a.load(file), u.Fragment)
	resolved, _ := target.(map[string]any)
	return file, resolved, u.Fragment
}

func (a *deprecationAudit) first(obj map[string]any) bool {
	key := reflect.ValueOf(obj)
	if obj == nil || a.seen[key] {
		return false
	}
	a.seen[key] = true
	return true
}

func (a *deprecationAudit) report(file, target string, obj map[string]any) {
	description, _ := obj["description"].(string)
	if obj["deprecated"] == true && !migrationCue.MatchString(description) {
		path := relativeToRoot(filepath.Join(a.dir, file), a.opts.RootDir)
		a.out = append(a.out, deprecationFinding(path, target, a.opts))
	}
}

func checkRule54(filePath string, doc *openapi3.T, opts AuditOptions) []Violation {
	dir := filepath.Dir(filepath.Join(opts.RootDir, filePath))
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	a := deprecationAudit{opts: opts, root: root, dir: dir, docs: make(map[string]map[string]any), seen: make(map[reflect.Value]bool)}
	files := entitySchemaFiles(dir)
	if strings.Contains(filepath.Base(dir), "_template") {
		files = append(files, filepath.Join(dir, filepath.Base(dir)+".yaml"))
	}
	api := filepath.Base(filePath)
	for _, path := range append(files, filepath.Join(dir, api)) {
		file := filepath.Base(path)
		raw := a.load(file)
		if file != api {
			a.schema(file, file, raw)
		}
		components, _ := getNestedMap(raw, "components")
		schemas, _ := getNestedMap(components, "schemas")
		for name, def := range schemas {
			schema, _ := def.(map[string]any)
			a.schema(file, name, schema)
		}
		a.content(file, "components", components)
	}
	if doc == nil || doc.Paths == nil {
		return a.out
	}
	raw := a.load(api)
	for _, path := range slices.Sorted(maps.Keys(doc.Paths.Map())) {
		item, _ := getNestedMap(raw, "paths", path)
		file := api
		for a.first(item) {
			if ref, ok := item["$ref"].(string); ok {
				file, item, _ = a.resolve(file, ref)
				continue
			}
			a.children(file, path, item)
			for _, method := range httpMethods {
				if op, ok := item[method].(map[string]any); ok {
					target := strings.ToUpper(method) + " " + path
					a.report(file, target, op)
					a.content(file, target, op)
				}
			}
			break
		}
	}
	return a.out
}

func (a *deprecationAudit) content(file, scope string, node any) {
	obj, _ := node.(map[string]any)
	if !a.first(obj) {
		return
	}
	if ref, ok := obj["$ref"].(string); ok {
		source, target, _ := a.resolve(file, ref)
		a.content(source, scope, target)
	}
	a.children(file, scope, obj)
}

func (a *deprecationAudit) children(file, scope string, obj map[string]any) {
	if schema, ok := obj["schema"].(map[string]any); ok {
		a.schema(file, scope, schema)
	}
	if body, ok := obj["requestBody"]; ok {
		a.content(file, scope+".requestBody", body)
	}
	for _, key := range []string{"requestBodies", "responses", "content", "parameters", "headers", "encoding"} {
		switch children := obj[key].(type) {
		case map[string]any:
			for name, child := range children {
				a.content(file, scope+"."+key+"."+name, child)
			}
		case map[any]any:
			for name, child := range children {
				a.content(file, fmt.Sprintf("%s.%s.%v", scope, key, name), child)
			}
		case []any:
			for i, child := range children {
				a.content(file, fmt.Sprintf("%s.%s[%d]", scope, key, i), child)
			}
		}
	}
}

func (a *deprecationAudit) schema(file, scope string, schema map[string]any) {
	if !a.first(schema) {
		return
	}
	for _, key := range []string{"properties", "$defs", "definitions"} {
		defs, _ := schema[key].(map[string]any)
		for name, def := range defs {
			child, _ := def.(map[string]any)
			target := scope + "." + name
			if key == "properties" {
				a.report(file, target, child)
			} else {
				target = scope + "." + key + "." + name
			}
			a.schema(file, target, child)
		}
	}
	if ref, ok := schema["$ref"].(string); ok {
		source, target, fragment := a.resolve(file, ref)
		name := filepath.Base(source)
		if fragment != "" {
			name = unescapeJSONPointer(filepath.Base(fragment))
		}
		a.schema(source, name, target)
	}
	for _, key := range []string{"items", "additionalProperties"} {
		if child, ok := schema[key].(map[string]any); ok {
			a.schema(file, scope+"."+key, child)
		}
	}
	for _, key := range []string{"allOf", "anyOf", "oneOf"} {
		parts, _ := schema[key].([]any)
		for i, part := range parts {
			child, _ := part.(map[string]any)
			target := fmt.Sprintf("%s.%s[%d]", scope, key, i)
			a.schema(file, target, child)
		}
	}
}

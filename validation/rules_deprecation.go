package validation

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// Rule 54 checks for a migration cue, not whether a named replacement exists.
var replacementTarget = `(?:\x60?(?:` + strings.Join(httpMethods, "|") + `)\s+/\S+|\x60?[\w/][\w./{}-]*\x60?)`
var migrationCue = regexp.MustCompile(`(?i)(?:^|[.!?:;]|\bdeprecated\s+)\s*(?:use|prefer)\s+` + replacementTarget + `(?:[.!;]?\s*$|[.!;]\s)|` +
	`\b(?:no replacement\b|(?:use|prefer)\s+` + replacementTarget + `\s+instead\b|` +
	`(?:removed|removal)\s+(?:in|on)\s+(?:version\s+)?(?:v\d+(?:alpha\d+|beta\d+)?|\d+(?:\.\d+)+|\d{4}(?:-\d\d-\d\d)?)\b|` +
	`(?:migrate\s+to|switch\s+to|replace\s+with|renamed\s+to|in\s+favou?r\s+of|` +
	`deprecated[.:,]?\s+(?:(?:snake_case\s+)?alias\s+of|duplicate\s+of|replaced\s+by|superseded\s+by))\s+[^[:space:].,;:]+)`)

func hasMigrationCue(description string) bool {
	return migrationCue.MatchString(strings.Join(strings.Fields(description), " "))
}

func deprecationFinding(filePath, target string, opts AuditOptions) Violation {
	return Violation{File: filePath, RuleNumber: 54, Severity: classifyDesignIssue(opts),
		Message: fmt.Sprintf("%s is deprecated. Describe the replacement, migration path, or removal timeline, or state that there is no replacement.", target)}
}

type deprecationAudit struct {
	opts       AuditOptions
	root       *os.Root
	dir        string
	docs       map[string]map[string]any
	seen       map[reflect.Value]bool
	references []func()
	out        []Violation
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
	scope := filepath.Base(file)
	if u.Fragment != "" {
		pointer := strings.TrimPrefix(u.Fragment, "/components/schemas/")
		parts := strings.Split(strings.TrimPrefix(pointer, "/"), "/")
		for i, part := range parts {
			parts[i] = unescapeJSONPointer(part)
		}
		scope = strings.Join(parts, ".")
	}
	return file, resolved, scope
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
	if obj["deprecated"] == true && !hasMigrationCue(description) {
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
	defer func() { _ = root.Close() }()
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
		for _, name := range sortedMapKeys(schemas) {
			schema, _ := schemas[name].(map[string]any)
			a.schema(file, name, schema)
		}
		a.content(file, "components", components)
	}
	if doc != nil && doc.Paths != nil {
		a.paths(api, doc)
	}
	for i := 0; i < len(a.references); i++ {
		a.references[i]()
	}
	return a.out
}

func (a *deprecationAudit) paths(api string, doc *openapi3.T) {
	raw := a.load(api)
	for _, path := range sortedMapKeys(doc.Paths.Map()) {
		item, _ := getNestedMap(raw, "paths", path)
		file := api
		for a.first(item) {
			if ref, ok := item["$ref"].(string); ok {
				var scope string
				file, item, scope = a.resolve(file, ref)
				if route, ok := strings.CutPrefix(scope, "paths."); ok {
					path = route
				}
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
}

func (a *deprecationAudit) reference(file string, obj map[string]any, visit func(string, string, map[string]any)) {
	if ref, ok := obj["$ref"].(string); ok {
		a.references = append(a.references, func() {
			source, target, name := a.resolve(file, ref)
			visit(source, name, target)
		})
	}
}

func (a *deprecationAudit) content(file, scope string, obj map[string]any) {
	if !a.first(obj) {
		return
	}
	a.reference(file, obj, a.content)
	a.children(file, scope, obj)
}

func (a *deprecationAudit) children(file, scope string, obj map[string]any) {
	if schema, ok := obj["schema"].(map[string]any); ok {
		a.schema(file, scope, schema)
	}
	if body, ok := obj["requestBody"].(map[string]any); ok {
		a.content(file, scope+".requestBody", body)
	}
	for _, key := range []string{"requestBodies", "responses", "content", "parameters", "headers", "encoding"} {
		entries := obj[key]
		if mixed, ok := entries.(map[any]any); ok {
			named := make(map[string]any, len(mixed))
			for name, value := range mixed {
				named[fmt.Sprint(name)] = value
			}
			entries = named
		}
		switch children := entries.(type) {
		case map[string]any:
			for _, name := range sortedMapKeys(children) {
				child, _ := children[name].(map[string]any)
				a.content(file, scope+"."+key+"."+name, child)
			}
		case []any:
			for i, entry := range children {
				child, _ := entry.(map[string]any)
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
		for _, name := range sortedMapKeys(defs) {
			child, _ := defs[name].(map[string]any)
			target := scope + "." + name
			if key == "properties" {
				a.report(file, target, child)
			} else {
				target = scope + "." + key + "." + name
			}
			a.schema(file, target, child)
		}
	}
	a.reference(file, schema, a.schema)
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

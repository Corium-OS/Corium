package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestExamplesValidateAgainstSchema checks every documented example against
// the schema it tells an editor to use, the way CI checks every example
// against `corium-agent validate`. An example that outgrows the schema, or a
// schema that outgrows the examples, is a lie either way.
//
// Each example also carries a yaml-language-server modeline pointing at the
// published schema, so the check covers both halves of the promise: the
// document validates, and the editor is pointed at something that exists.
func TestExamplesValidateAgainstSchema(t *testing.T) {
	t.Parallel()

	dir, err := configDir()
	if err != nil {
		t.Fatalf("configDir() = %v", err)
	}

	examples, err := filepath.Glob(filepath.Join(dir, "..", "..", "docs", "examples", "*.yaml"))
	if err != nil {
		t.Fatalf("listing examples: %v", err)
	}

	if len(examples) == 0 {
		t.Fatal("no examples found; the glob has rotted")
	}

	for _, path := range examples {
		t.Run(filepath.Base(path), func(t *testing.T) {
			t.Parallel()

			data, err := os.ReadFile(path) // #nosec G304
			if err != nil {
				t.Fatalf("reading: %v", err)
			}

			var document any
			if err := yaml.Unmarshal(data, &document); err != nil {
				t.Fatalf("parsing example: %v", err)
			}

			// The same two shapes config.Parse tells apart: a `corium` key
			// means embedded, a top-level `role` means standalone.
			var schemaPath string

			if root, ok := document.(map[string]any); ok {
				if _, embedded := root["corium"]; embedded {
					schemaPath = cloudConfigSchema
				}
			}

			if schemaPath == "" {
				schemaPath = coriumSchema
			}

			check := &schemaCheck{
				t:         t,
				validator: newValidator(filepath.Join(dir, "testdata")),
			}

			check.against(schemaPath, document)

			modeline := "# yaml-language-server: $schema=" + schemaBaseURL + "/latest/" + schemaPath

			if !strings.Contains(string(data), modeline) {
				t.Errorf("example carries no %s modeline; every example ships the editor setup it demonstrates", modeline)
			}
		})
	}
}

// schemaBaseURL is where the Pages site serves website/static, and therefore
// where the published schemas live. It appears here and in the modelines of
// the examples; if the site moves, this test is what forces the examples
// along.
const schemaBaseURL = "https://corium-os.github.io/Corium/schema"

// TestValidatorRejectsWhatItShould proves the subset validator is not
// vacuous: each document here is wrong in a way the schema itself must
// catch, whatever `corium-agent validate` would say about it later.
func TestValidatorRejectsWhatItShould(t *testing.T) {
	t.Parallel()

	dir, err := configDir()
	if err != nil {
		t.Fatalf("configDir() = %v", err)
	}

	tests := []struct {
		name     string
		document string
		want     string
	}{
		{
			name:     "unknown key",
			document: "role: single\nroll: controller\n",
			want:     "unknown key",
		},
		{
			name:     "value no enum accepts",
			document: "role: single\nnetwork:\n  cni: weave\n",
			want:     "not one of the accepted values",
		},
		{
			name:     "string where an integer belongs",
			document: "role: single\nha:\n  virtualRouterID: ten\n",
			want:     "is a string, want a integer",
		},
		{
			name:     "list item missing a required key",
			document: "role: single\nzfs:\n  - vdevs:\n      - devices: [/dev/sdb]\n",
			want:     "required",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			// One validator per subtest: the file cache is not safe for
			// parallel readers, and the read is cheap.
			schemas := newValidator(filepath.Join(dir, "testdata"))

			var document any
			if err := yaml.Unmarshal([]byte(test.document), &document); err != nil {
				t.Fatalf("parsing: %v", err)
			}

			problems := schemas.against(t, coriumSchema, document)

			found := false
			for _, problem := range problems {
				if strings.Contains(problem, test.want) {
					found = true
				}
			}

			if !found {
				t.Errorf("validate() found nothing about %q; problems were: %v", test.want, problems)
			}
		})
	}
}

// against validates a document and returns the problems, for the tests that
// assert on them directly.
func (v *validator) against(t *testing.T, schemaPath string, document any) []string {
	t.Helper()

	schema, err := v.load(schemaPath)
	if err != nil {
		t.Fatalf("loading %s: %v", schemaPath, err)
	}

	return v.validate(schema, document, "document")
}

// validator is a draft-07 subset validator covering exactly the keywords the
// generator emits: type, enum, oneOf, properties, required,
// additionalProperties, items and $ref. No third-party validator, per the
// no-dependency decision this generator lives under.
type validator struct {
	// dir is where external $ref targets are resolved.
	dir string

	// files caches schemas loaded by relative name.
	files map[string]map[string]any
}

func newValidator(dir string) *validator {
	return &validator{dir: dir, files: map[string]map[string]any{}}
}

// schemaCheck validates one document against one generated schema file,
// turning the problems it finds into test failures.
type schemaCheck struct {
	t         *testing.T
	validator *validator
}

func (c *schemaCheck) against(schemaPath string, document any) {
	c.t.Helper()

	for _, problem := range c.validator.against(c.t, schemaPath, document) {
		c.t.Errorf("%s", problem)
	}
}

// load reads a schema file, which for the generator's output is always JSON.
func (v *validator) load(name string) (map[string]any, error) {
	if cached, ok := v.files[name]; ok {
		return cached, nil
	}

	data, err := os.ReadFile(filepath.Join(v.dir, name)) // #nosec G304
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}

	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", name, err)
	}

	v.files[name] = schema

	return schema, nil
}

// validate returns every problem it finds, the way config.Validate does:
// reporting all of them beats a reboot per mistake.
func (v *validator) validate(schema, document any, where string) []string {
	var problems []string

	v.check(schema, schema, document, where, &problems)

	return problems
}

// check validates one document fragment against one schema fragment. root is
// the schema document the fragment was reached through, so internal
// references (#/definitions/...) resolve.
func (v *validator) check(root, schema, document any, where string, problems *[]string) {
	// A boolean schema is draft-07 shorthand: true accepts everything, false
	// accepts nothing. The generator emits them only as additionalProperties
	// values.
	if reject, ok := schema.(bool); ok {
		if !reject {
			*problems = append(*problems, fmt.Sprintf("%s: unexpected; nothing is accepted here", where))
		}

		return
	}

	typed, ok := schema.(map[string]any)
	if !ok {
		return
	}

	// $ref comes first: a reference replaces its containing schema.
	if ref, ok := typed["$ref"]; ok {
		v.checkRef(root, ref.(string), document, where, problems)

		return
	}

	if oneOf, ok := typed["oneOf"]; ok {
		matches := 0

		for _, branch := range oneOf.([]any) {
			var branchProblems []string
			v.check(root, branch, document, where, &branchProblems)

			if len(branchProblems) == 0 {
				matches++
			}
		}

		if matches != 1 {
			*problems = append(*problems, fmt.Sprintf("%s: matches %d of the oneOf branches, want exactly 1", where, matches))
		}
	}

	if enum, ok := typed["enum"]; ok {
		if !inList(enum.([]any), document) {
			*problems = append(*problems, fmt.Sprintf("%s: %v is not one of the accepted values", where, shorthand(document)))
		}
	}

	if expected, ok := typed["type"]; ok {
		v.checkType(expected.(string), document, where, problems)
	}

	switch value := document.(type) {
	case map[string]any:
		v.checkObject(root, typed, value, where, problems)
	case []any:
		v.checkArray(root, typed, value, where, problems)
	}
}

func (v *validator) checkRef(root any, ref string, document any, where string, problems *[]string) {
	if !strings.HasPrefix(ref, "#/") {
		// An external reference: a sibling schema file, resolved against the
		// directory the referencing schema was loaded from.
		external, err := v.load(ref)
		if err != nil {
			*problems = append(*problems, fmt.Sprintf("%s: loading %s: %v", where, ref, err))

			return
		}

		v.check(external, external, document, where, problems)

		return
	}

	node := root

	for _, token := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		mapping, ok := node.(map[string]any)
		if !ok {
			*problems = append(*problems, fmt.Sprintf("%s: reference %s does not resolve", where, ref))

			return
		}

		node, ok = mapping[token]
		if !ok {
			*problems = append(*problems, fmt.Sprintf("%s: reference %s does not resolve", where, ref))

			return
		}
	}

	v.check(root, node, document, where, problems)
}

// checkObject validates a mapping: the keys it declares, the keys it
// requires, and the keys it refuses.
func (v *validator) checkObject(root any, schema map[string]any, document map[string]any, where string, problems *[]string) {
	properties, hasProperties := schema["properties"].(map[string]any)

	if required, ok := schema["required"]; ok {
		for _, name := range required.([]any) {
			if _, present := document[name.(string)]; !present {
				*problems = append(*problems, fmt.Sprintf("%s.%s: required", where, name))
			}
		}
	}

	for key, value := range document {
		child := fmt.Sprintf("%s.%s", where, key)

		property, known := properties[key]
		if known {
			v.check(root, property, value, child, problems)

			continue
		}

		if !hasProperties {
			continue
		}

		additional, present := schema["additionalProperties"]
		if !present {
			continue
		}

		if reject, isBool := additional.(bool); isBool {
			if !reject {
				*problems = append(*problems, fmt.Sprintf("%s: unknown key; the schema accepts no key by this name", child))
			}

			continue
		}

		v.check(root, additional, value, child, problems)
	}
}

func (v *validator) checkArray(root any, schema map[string]any, document []any, where string, problems *[]string) {
	items, ok := schema["items"]
	if !ok {
		return
	}

	for i, element := range document {
		v.check(root, items, element, fmt.Sprintf("%s[%d]", where, i), problems)
	}
}

func (v *validator) checkType(expected string, document any, where string, problems *[]string) {
	var got string

	switch document.(type) {
	case map[string]any:
		got = "object"
	case []any:
		got = "array"
	case string:
		got = "string"
	case bool:
		got = "boolean"
	case int, int64, uint64:
		got = "integer"
	case float64:
		got = "number"
	case nil:
		// YAML null decodes to nil, and an omitted block and an empty block
		// mean the same thing to the configuration. The schema treats null as
		// absent rather than as a type error, mirroring the decoder.
		return
	}

	if got != expected && (expected != "number" || got != "integer") {
		*problems = append(*problems, fmt.Sprintf("%s: is a %s, want a %s", where, got, expected))
	}
}

func inList(list []any, value any) bool {
	for _, candidate := range list {
		if candidate == value {
			return true
		}
	}

	return false
}

// shorthand renders a value for an error message without dumping a whole
// nested document into it.
func shorthand(value any) string {
	text := fmt.Sprintf("%v", value)
	if len(text) > 40 {
		text = text[:40] + "…"
	}

	return text
}

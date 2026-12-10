// Command genschema generates the JSON Schema of the `corium:` configuration
// block from internal/config: the types for the shape, the doc comments for
// the descriptions, and the Values() methods for the enums.
//
// Everything it emits is derived rather than restated, so the schema cannot
// drift from the code it describes. A test in this package fails when the
// committed schema files no longer match what this command generates;
// `go generate ./...` (or `mise run test-update`) rewrites them.
//
// The command lives in a subpackage, rather than in internal/config itself,
// so that go/parser and friends stay out of the binaries that ship on a node.
// It is a build tool, never a dependency of one. Standard library only, per
// ADR 13's no-third-party rule for this surface.
//
// Two schemas are written, because a document arrives in two shapes (see
// config.Parse): the block alone, and a cloud-config with the block embedded.
//
//   - corium.schema.json: the `corium:` block at the top level, for
//     /etc/corium/config.yaml, standalone files and `cctl apply` input.
//   - corium-cloud-config.schema.json: a cloud-config whose `corium` property
//     points at the first, every other top-level key left open. Only `corium`
//     is described: composing with cloud-init's own schema is deliberately not
//     attempted, because that schema sets additionalProperties: false at the
//     top level and no allOf can repair that. A wrapper that knows only
//     `corium` trades completion for `write_files` and friends against staying
//     true, licence-clean and unpinned.
//
// Both targets are draft-07, the newest draft yaml-language-server supports,
// so editors (VS Code, Neovim, Helix, JetBrains) can complete and check a
// node's configuration while it is being written.
//
// The generated files are written to three places:
//
//   - internal/config/testdata/, the golden copies the drift test compares
//     against;
//   - website/static/schema/<version>/, the published copy a modeline can
//     point at, versioned so a pinned modeline keeps meaning the same thing;
//   - website/static/schema/latest/, for documents that want to track main.
//
// schemaVersion is the versioned path the published copies live under. Bump
// it in the release that ships a schema change; earlier directories stay in
// the tree and keep serving, which is the whole point of versioning.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/Corium-OS/Corium/internal/config"
)

// draft07 is the JSON Schema dialect the generated files declare. Draft 7 is
// the newest one yaml-language-server supports, which makes it the newest one
// worth generating.
const draft07 = "http://json-schema.org/draft-07/schema#"

// schemaVersion is the versioned path the published copies of the schema are
// served under, and the version a released modeline pins. Bump it in the same
// release that ships the schema change it appears in.
const schemaVersion = "v0.7"

// coriumSchema and cloudConfigSchema are the two files the generator writes,
// in both roles: golden test data and published schema.
const (
	coriumSchema      = "corium.schema.json"
	cloudConfigSchema = "corium-cloud-config.schema.json"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "genschema:", err)

		os.Exit(1)
	}
}

func run() error {
	dir, err := configDir()
	if err != nil {
		return err
	}

	block, cloud, err := generate(filepath.Join(dir, "types.go"))
	if err != nil {
		return err
	}

	for _, write := range []struct {
		path    string
		content []byte
	}{
		{filepath.Join(dir, "testdata", coriumSchema), block},
		{filepath.Join(dir, "testdata", cloudConfigSchema), cloud},
		{filepath.Join(siteSchemaDir(dir), schemaVersion, coriumSchema), block},
		{filepath.Join(siteSchemaDir(dir), schemaVersion, cloudConfigSchema), cloud},
		{filepath.Join(siteSchemaDir(dir), "latest", coriumSchema), block},
		{filepath.Join(siteSchemaDir(dir), "latest", cloudConfigSchema), cloud},
	} {
		if err := os.MkdirAll(filepath.Dir(write.path), 0o750); err != nil {
			return fmt.Errorf("creating %s: %w", filepath.Dir(write.path), err)
		}

		if err := os.WriteFile(write.path, write.content, 0o600); err != nil {
			return fmt.Errorf("writing %s: %w", write.path, err)
		}

		fmt.Println("wrote", write.path)
	}

	return nil
}

// configDir returns the directory holding types.go. `go generate` runs this
// command from internal/config, and `go test` runs the drift test from
// internal/config/genschema, so one of the two must hold it.
func configDir() (string, error) {
	for _, candidate := range []string{".", ".."} {
		info, err := os.Stat(filepath.Join(candidate, "types.go"))

		if err == nil && !info.IsDir() {
			return candidate, nil
		}
	}

	return "", errors.New(
		"types.go not found in . or ..; run from internal/config (go generate) " +
			"or internal/config/genschema (go test)")
}

// siteSchemaDir returns the website's static schema directory, which Hugo
// publishes verbatim at the site root. It sits two levels above the config
// package, through internal/: config → internal → repository root.
func siteSchemaDir(configDir string) string {
	return filepath.Join(configDir, "..", "..", "website", "static", "schema")
}

// generate builds both schemas. The source file is types.go rather than any
// reflection the runtime could offer, because reflection cannot see doc
// comments: the comments are the descriptions, and they are read where they
// live.
func generate(source string) (block, cloud []byte, err error) {
	docs, err := parseComments(source)
	if err != nil {
		return nil, nil, err
	}

	builder := &schemaBuilder{docs: docs, definitions: map[string]any{}}

	root := builder.rootSchema()

	block, err = marshalSchema(root)
	if err != nil {
		return nil, nil, err
	}

	wrapper := map[string]any{
		"$schema": draft07,
		"title":   "Corium cloud-config",
		"description": strings.Join([]string{
			"A cloud-config document carrying a `corium:` block.",
			"",
			"Only the `corium` key is described here. Every other top-level key belongs to cloud-init and is accepted as-is, which trades completion for `write_files` and friends against staying true to the cloud-config schema cloud-init itself publishes: that schema rejects unknown top-level keys outright, so no composition with it can admit a `corium` key at all.",
			"",
			"The `corium` key is optional, and a document without one is a valid cloud-config that provisions no Corium role.",
		}, "\n"),
		"type": "object",
		"properties": map[string]any{
			"corium": map[string]any{
				"$ref":        coriumSchema,
				"description": "The Corium configuration of this node.",
			},
		},
		"additionalProperties": true,
	}

	cloud, err = marshalSchema(wrapper)
	if err != nil {
		return nil, nil, err
	}

	return block, cloud, nil
}

// marshalSchema renders a schema deterministically: encoding/json sorts map
// keys, so the same input always produces the same bytes.
func marshalSchema(schema map[string]any) ([]byte, error) {
	encoded, err := json.MarshalIndent(schema, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshalling schema: %w", err)
	}

	return append(encoded, '\n'), nil
}

// structComments maps a struct's name to its fields' doc comments, and the
// struct's own doc comment to the empty field name.
type structComments map[string]map[string]string

// parseComments reads the doc comments of every struct in a source file.
//
// The generator works from the AST rather than from go/doc, because go/doc
// models types and functions but not fields, and the fields are what a schema
// describes.
func parseComments(source string) (structComments, error) {
	fset := token.NewFileSet()

	file, err := parser.ParseFile(fset, source, nil, parser.ParseComments) // #nosec G304
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", source, err)
	}

	comments := structComments{}

	for _, declaration := range file.Decls {
		// A GenDecl wraps one `type` block; only its struct members matter.
		general, ok := declaration.(*ast.GenDecl)
		if !ok {
			continue
		}

		for _, spec := range general.Specs {
			typeSpec, ok := spec.(*ast.TypeSpec)
			if !ok {
				continue
			}

			structType, ok := typeSpec.Type.(*ast.StructType)
			if !ok || structType.Fields == nil {
				continue
			}

			fields := map[string]string{}

			if typeSpec.Doc != nil {
				fields[""] = cleanComment(typeSpec.Doc)
			}

			for _, field := range structType.Fields.List {
				// Embedded and grouped fields carry no single name to key a
				// description by; none of the schema's types use them.
				if len(field.Names) != 1 || field.Doc == nil {
					continue
				}

				fields[field.Names[0].Name] = cleanComment(field.Doc)
			}

			comments[typeSpec.Name.Name] = fields
		}
	}

	return comments, nil
}

// cleanComment normalises a doc comment into description prose: the markers
// go, the paragraphs stay, and the line wrapping does not, because an editor
// wraps for itself and committed line breaks age badly.
func cleanComment(group *ast.CommentGroup) string {
	var paragraphs, lines []string

	for _, line := range group.List {
		text := strings.TrimSpace(strings.TrimPrefix(line.Text, "//"))

		if text == "" {
			if len(lines) > 0 {
				paragraphs = append(paragraphs, strings.Join(lines, " "))
				lines = nil
			}

			continue
		}

		lines = append(lines, text)
	}

	if len(lines) > 0 {
		paragraphs = append(paragraphs, strings.Join(lines, " "))
	}

	return strings.Join(paragraphs, "\n\n")
}

// schemaBuilder turns reflected types into schema fragments, collecting the
// named struct types it meets into definitions so each is written once and
// referenced everywhere it appears.
type schemaBuilder struct {
	docs        structComments
	definitions map[string]any
}

// rootSchema assembles the standalone schema: the Config type inline at the
// top, and every other named type it reaches in definitions.
func (b *schemaBuilder) rootSchema() map[string]any {
	root := b.objectSchema(reflect.TypeOf(config.Config{}), "Config")
	root["$schema"] = draft07
	root["title"] = "Corium configuration"

	if len(b.definitions) > 0 {
		root["definitions"] = b.definitions
	}

	return root
}

// schemaFor maps one Go type to its schema fragment.
func (b *schemaBuilder) schemaFor(t reflect.Type) map[string]any {
	// A pointer is only a way of saying "absent means something": the schema
	// for the pointee says everything the property has to say.
	if t.Kind() == reflect.Pointer {
		return b.schemaFor(t.Elem())
	}

	// WireGuardAddresses accepts a scalar or a list, and says so with its own
	// unmarshaller. The generator cannot read a method's behaviour, so the
	// one type in the schema whose shape its Go kind does not describe is
	// named here rather than guessed at.
	if t.Name() == "WireGuardAddresses" {
		return map[string]any{
			"oneOf": []any{
				map[string]any{"type": "string"},
				map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			},
		}
	}

	// An enum is a named string type with a Values() method. Reflection
	// cannot list a type's constants, which is why the method exists: it is
	// the one list, read by validation and by this generator both.
	if values, ok := enumValues(t); ok {
		return map[string]any{"type": "string", "enum": values}
	}

	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}

	case reflect.Bool:
		return map[string]any{"type": "boolean"}

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}

	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}

	case reflect.Slice:
		return map[string]any{"type": "array", "items": b.schemaFor(t.Elem())}

	case reflect.Map:
		return b.mapSchema(t)

	case reflect.Struct:
		if t.Name() == "" {
			break
		}

		return b.definitionSchema(t)
	}

	return map[string]any{"description": "unsupported type " + t.String()}
}

// mapSchema maps a Go map to an object schema. A map of empty interface values
// is a passthrough (k0s.patch, addons[].values, ZFS properties): an object
// with no constraints on what it holds, because Corium does not interpret
// what is inside it and a schema that pretended to know would lie.
func (b *schemaBuilder) mapSchema(t reflect.Type) map[string]any {
	schema := map[string]any{"type": "object"}

	switch t.Elem().Kind() {
	case reflect.Interface:
		// Passthrough: no additionalProperties, so everything below is open.
	case reflect.String:
		schema["additionalProperties"] = map[string]any{"type": "string"}
	default:
		schema["additionalProperties"] = b.schemaFor(t.Elem())
	}

	return schema
}

// enumValues calls a named string type's Values() method. It returns false for
// every type without one, which is how the generator knows a field is an enum
// without hardcoding a list of names.
func enumValues(t reflect.Type) ([]any, bool) {
	if t.Kind() != reflect.String || t.Name() == "" {
		return nil, false
	}

	method, ok := t.MethodByName("Values")
	if !ok {
		return nil, false
	}

	// The method takes no arguments beyond its receiver and returns one
	// slice; anything else is not the convention this generator is built on.
	methodType := method.Type
	if methodType.NumIn() != 1 || methodType.NumOut() != 1 || methodType.Out(0).Kind() != reflect.Slice {
		return nil, false
	}

	result := method.Func.Call([]reflect.Value{reflect.New(t).Elem()})[0]

	values := make([]any, result.Len())
	for i := range values {
		values[i] = fmt.Sprintf("%v", result.Index(i).Interface())
	}

	return values, true
}

// definitionSchema emits a named struct type as a definition, and returns the
// reference to it. The definition is registered before it is built, so a type
// that (indirectly) contains itself terminates.
func (b *schemaBuilder) definitionSchema(t reflect.Type) map[string]any {
	name := t.Name()

	if _, seen := b.definitions[name]; seen {
		return map[string]any{"$ref": "#/definitions/" + name}
	}

	b.definitions[name] = map[string]any{}

	b.definitions[name] = b.objectSchema(t, name)

	return map[string]any{"$ref": "#/definitions/" + name}
}

// objectSchema builds the schema of a struct type: one property per field,
// keyed by its yaml name, described by its doc comment, and required when the
// tag carries no omitempty -- the fields a strict decode insists on seeing,
// since a field that marshals unconditionally is a field the document is
// expected to carry.
func (b *schemaBuilder) objectSchema(t reflect.Type, name string) map[string]any {
	properties := map[string]any{}
	var required []any

	for _, field := range reflect.VisibleFields(t) {
		tag := field.Tag.Get("yaml")
		if tag == "" || tag == "-" {
			continue
		}

		options := strings.Split(tag, ",")
		optional := false

		for _, option := range options[1:] {
			if option == "omitempty" {
				optional = true
			}
		}

		// role is the one field the schema deliberately does not require,
		// even though its tag carries no omitempty. Validation demands it
		// unless the api: block says the node is waiting to be told what it
		// is -- a cross-field rule, and cross-field rules stay in
		// validate.go. Demanding it here would mark every waiting node's
		// document invalid, which is the one document the schema must not
		// reject.
		if name == "Config" && options[0] == "role" {
			optional = true
		}

		property := b.schemaFor(field.Type)

		if description, ok := b.docs[name][field.Name]; ok {
			property["description"] = description
		}

		properties[options[0]] = property

		if !optional {
			required = append(required, options[0])
		}
	}

	schema := map[string]any{
		"type":                 "object",
		"title":                name,
		"properties":           properties,
		"additionalProperties": false,
	}

	if len(required) > 0 {
		schema["required"] = required
	}

	if description, ok := b.docs[name][""]; ok {
		schema["description"] = description
	}

	return schema
}

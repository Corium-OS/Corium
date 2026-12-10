package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/Corium-OS/Corium/internal/config"
)

// update rewrites the generated schema files when set. Golden files are
// regenerated with an explicit -update, never by hand (AGENTS.md §8):
// `go test ./internal/config/genschema -update`, or `mise run test-update`.
var update = flag.Bool("update", false, "rewrite the generated schema files")

// TestSchemasMatchCommitted fails when the committed schema files no longer
// match what the generator produces: the schema cannot drift from the code it
// describes. With -update it rewrites them instead.
//
// It is deliberately not parallel: with -update it writes the files the other
// tests in this package read, and a reader racing the writer sees a file that
// is half of one schema and half of another. It runs first, and the parallel
// tests resume once it is done.
func TestSchemasMatchCommitted(t *testing.T) {
	dir, err := configDir()
	if err != nil {
		t.Fatalf("configDir() = %v", err)
	}

	block, cloud, err := generate(filepath.Join(dir, "types.go"))
	if err != nil {
		t.Fatalf("generate() = %v", err)
	}

	committed := map[string][]byte{
		filepath.Join(dir, "testdata", coriumSchema):                        block,
		filepath.Join(dir, "testdata", cloudConfigSchema):                   cloud,
		filepath.Join(siteSchemaDir(dir), schemaVersion, coriumSchema):      block,
		filepath.Join(siteSchemaDir(dir), schemaVersion, cloudConfigSchema): cloud,
		filepath.Join(siteSchemaDir(dir), "latest", coriumSchema):           block,
		filepath.Join(siteSchemaDir(dir), "latest", cloudConfigSchema):      cloud,
	}

	for path, want := range committed {
		if *update {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Errorf("creating %s: %v", filepath.Dir(path), err)
			}

			if err := os.WriteFile(path, want, 0o644); err != nil {
				t.Errorf("writing %s: %v", path, err)
			}

			continue
		}

		got, err := os.ReadFile(path) // #nosec G304
		if err != nil {
			t.Errorf("reading %s: %v; regenerate with `go test ./internal/config/genschema -update`", path, err)

			continue
		}

		if !bytes.Equal(got, want) {
			t.Errorf("%s is stale: regenerate with `go test ./internal/config/genschema -update`", path)
		}
	}
}

// TestEnumValuesAreUsable guards the convention the whole design rests on:
// every Values() is the single list its enum is drawn from, so a value pasted
// twice or a list left empty is caught here rather than in a generated schema.
func TestEnumValuesAreUsable(t *testing.T) {
	t.Parallel()

	for name, values := range map[string][]string{
		"Role":           enumList(config.Role("").Values()),
		"CNI":            enumList(config.CNI("").Values()),
		"StorageType":    enumList(config.StorageType("").Values()),
		"UpgradePolicy":  enumList(config.UpgradePolicy("").Values()),
		"RAIDFilesystem": enumList(config.RAIDFilesystem("").Values()),
		"ZFSVdevType":    enumList(config.ZFSVdevType("").Values()),
		"TaintEffect":    enumList(config.TaintEffect("").Values()),
	} {
		if len(values) == 0 {
			t.Errorf("%s.Values() is empty; an enum with no value cannot be expressed", name)
		}

		seen := make(map[string]bool, len(values))
		for _, value := range values {
			if value == "" {
				t.Errorf("%s.Values() contains the empty string; absence is not a value", name)
			}

			if seen[value] {
				t.Errorf("%s.Values() lists %q twice", name, value)
			}

			seen[value] = true
		}
	}
}

// enumList converts the typed slice a Values() method returns into plain
// strings, so one test can check every enum without one case per type.
func enumList[T ~string](values []T) []string {
	list := make([]string, len(values))
	for i, value := range values {
		list[i] = string(value)
	}

	return list
}

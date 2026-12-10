package config

// The JSON Schema of the corium: block is generated from this package: the
// types in types.go for the shape, the doc comments for the descriptions, the
// Values() methods for the enums.
//
// The generator lives in genschema/ so that go/parser and friends stay out of
// the binaries that ship on a node -- it is a build tool, never a dependency of
// one. A test in that package fails when the committed schema files drift from
// what the generator produces.
//
//go:generate go run ./genschema

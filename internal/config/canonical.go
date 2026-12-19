package config

import (
	"math"
	"reflect"
	"strings"
)

// canonicalise normalises a freshly decoded configuration, so that the same
// document decodes to the same tree however its numbers happen to be written
// and however its empty collections happen to be spelled (#122, both found by
// the FuzzParse round trip).
//
// The node depends on that fixed point twice: it records what it applied
// through Document(), and it diffs the next apply against a fresh parse of
// that recording. Two writings of one configuration that decode differently
// make the diff see a change the operator never made.
func (c *Config) canonicalise() {
	// The passthrough trees, whose numbers a whole float and an int spell
	// differently.
	c.K0s.Patch = canonicalTree(c.K0s.Patch)

	for i := range c.Addons {
		c.Addons[i].Values = canonicalTree(c.Addons[i].Values)
	}

	// Every collection field, whose absent and empty forms the round trip
	// collapses in one direction per field.
	canonicaliseCollections(reflect.ValueOf(c).Elem())
}

// canonicalTree canonicalises a decoded map[string]any in place.
func canonicalTree(tree map[string]any) map[string]any {
	for key, value := range tree {
		tree[key] = canonical(value)
	}

	return tree
}

// canonical normalises one decoded passthrough value.
//
// Whole floats become ints, which the round trip preserves: an int renders
// and re-parses as an int. Everything else passes through as it decoded --
// the trees are passthrough by contract, and this rewrites what they mean
// only where two writings of the same value would otherwise decode
// differently.
func canonical(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return canonicalTree(typed)

	case map[any]any:
		// Rebuilt rather than mutated: keys are immutable, and one of them
		// may be the whole float that has to become an int.
		result := make(map[any]any, len(typed))

		for key, inner := range typed {
			result[canonical(key)] = canonical(inner)
		}

		return result

	case []any:
		for i, element := range typed {
			typed[i] = canonical(element)
		}

		return typed

	case float64:
		// 2^53 rather than the int64 bound: every whole float in that range
		// is exact, so the int loses nothing. Beyond it a float renders and
		// re-parses as a float either way, and converting it would trade a
		// working comparison for a silent rounding.
		const exact = 1 << 53

		if typed == math.Trunc(typed) && typed >= -exact && typed < exact {
			return int(typed)
		}

		return typed

	default:
		return typed
	}
}

// canonicaliseCollections gives every collection field of a decoded
// configuration the one form its own round trip returns.
//
// The decoder is honest about how a document was written -- an empty
// collection and an absent one are different values -- and Document() is
// honest about what it writes back, which collapses the two in a different
// direction per field: a field marked omitempty omits both, so the form that
// comes back from a re-parse is nil; a field that always marshals writes []
// or {} for both, so the form that comes back is empty but present. Matching
// that here makes Parse a fixed point of the record-and-reparse the node's
// baseline rests on, whatever the incoming document spelled.
func canonicaliseCollections(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			canonicaliseCollections(v.Elem())
		}

	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			field := v.Field(i)

			if field.Kind() == reflect.Slice || field.Kind() == reflect.Map {
				if field.Len() == 0 && field.CanSet() {
					canonicaliseAbsent(field, strings.Contains(
						v.Type().Field(i).Tag.Get("yaml"), "omitempty"))
				}
			}

			canonicaliseCollections(field)
		}

	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			canonicaliseCollections(v.Index(i))
		}
	}
}

// canonicaliseAbsent settles a collection with nothing in it: nil when the
// field omits its empties, present-but-empty when it always marshals.
func canonicaliseAbsent(field reflect.Value, omitempty bool) {
	switch {
	case omitempty:
		field.Set(reflect.Zero(field.Type()))

	case field.IsNil():
		if field.Kind() == reflect.Map {
			field.Set(reflect.MakeMap(field.Type()))
		} else {
			field.Set(reflect.MakeSlice(field.Type(), 0, 0))
		}
	}
}

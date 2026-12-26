package ormpb

import (
	"errors"
	"fmt"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// RefByNumber answers a [Ref] that says a number and no name.
//
// It is enough for [Ref.Access] and not for a schema: the graph resolves a ref
// of an index and the `from` of an edge by name and number both, and refuses
// one that leaves either out.
func RefByNumber(n int) *Ref {
	return Ref_builder{Number: int32(n)}.Build()
}

// RefByName answers a [Ref] that says a name and no number.
//
// It is enough for [Ref.Access] and not for a schema: the graph resolves a ref
// of an index and the `from` of an edge by name and number both, and refuses
// one that leaves either out.
func RefByName(name string) *Ref {
	return Ref_builder{Name: name}.Build()
}

// Access answers the field of desc that r names, by its number, by its name, or
// by both, which must then be of one field. An empty ref is an error.
//
// This is looser than what the graph does, which does not resolve by it: a ref
// of an index and the `from` of an edge are resolved by name and number both,
// and one that Access answers for having either is refused there.
func (r *Ref) Access(desc protoreflect.FieldDescriptors) (protoreflect.FieldDescriptor, error) {
	number := r.GetNumber()
	name := r.GetName()
	if number == 0 && name == "" {
		return nil, errors.New("empty ref")
	}

	var field protoreflect.FieldDescriptor
	if number > 0 {
		field = desc.ByNumber(protoreflect.FieldNumber(number))
		if field == nil {
			return nil, fmt.Errorf("unknown number: %d", number)
		}

		name_ := string(field.Name())
		if name != "" && name != name_ {
			return nil, fmt.Errorf("name not matched with the number: expected %d:%q but was %q", number, name_, name)
		}
	} else {
		// name != ""
		field = desc.ByName(protoreflect.Name(name))
		if field == nil {
			return nil, fmt.Errorf("unknown name: %q", name)
		}
	}

	return field, nil
}

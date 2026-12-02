// Package goname names a proto declaration in Go as protoc-gen-go does.
//
// It is the one place this module says what a message or an enum is called
// in the Go that protoc-gen-go writes, so that the graph, which refuses an
// entity by that name, and gogen, which writes a field's type by it, cannot
// say two things. It does not import protogen, so `graph` can use it without
// linking Go's compiler front end (see the package comment of gogen).
package goname

import (
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// Of answers the name protoc-gen-go gives the Go type of a message or an enum:
// its full name less its file's package, camel-cased, where a nesting `.`
// becomes `_`. It is what protogen's newGoIdent does, which is not exported:
// `Unit.Kind` is `Unit_Kind`, `chan` is `Chan`, `my_kind` is `MyKind`.
func Of(d protoreflect.Descriptor) string {
	name := strings.TrimPrefix(string(d.FullName()), string(d.ParentFile().Package())+".")
	return GoCamelCase(name)
}

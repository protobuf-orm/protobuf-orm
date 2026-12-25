package gogen_test

import (
	"testing"

	"github.com/protobuf-orm/protobuf-orm/graph/gogen"
	"github.com/protobuf-orm/protobuf-orm/internal/examples/graphtest"
	"github.com/protobuf-orm/protobuf-orm/internal/examples/library"
	"github.com/protobuf-orm/protobuf-orm/ormpb"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/pluginpb"
)

// goName resolves a GoIdent to its bare type name (ignoring the import path),
// which is enough to assert the type-mapping logic.
func goName(id protogen.GoIdent) string { return id.GoName }

func TestGoType(t *testing.T) {
	mapping := graphtest.File_graphtest_field_type_mapping_proto.Messages().ByName("FieldTypeMapping").Fields()
	value := graphtest.File_graphtest_field_proto.Messages().ByName("ValueField").Fields()
	maps := graphtest.File_graphtest_field_proto.Messages().ByName("MapField").Fields()
	user := library.File_library_user_proto.Messages().ByName("User").Fields()

	for _, tc := range []struct {
		name  string
		field protoreflect.FieldDescriptor
		typ   ormpb.Type
		want  string
	}{
		{"int32", mapping.ByName("v_i32"), ormpb.Type_TYPE_INT32, "int32"},
		{"uint32", mapping.ByName("v_u32"), ormpb.Type_TYPE_UINT32, "uint32"},
		{"int64", mapping.ByName("v_i64"), ormpb.Type_TYPE_INT64, "int64"},
		{"sint64", mapping.ByName("v_si64"), ormpb.Type_TYPE_SINT64, "int64"},
		{"float", mapping.ByName("v_f32"), ormpb.Type_TYPE_FLOAT, "float32"},
		{"double", mapping.ByName("v_f64"), ormpb.Type_TYPE_DOUBLE, "float64"},
		{"bool", mapping.ByName("v_bool"), ormpb.Type_TYPE_BOOL, "bool"},
		{"string", mapping.ByName("v_string"), ormpb.Type_TYPE_STRING, "string"},
		{"bytes", mapping.ByName("v_bytes"), ormpb.Type_TYPE_BYTES, "[]byte"},
		{"uuid", user.ByNumber(1), ormpb.Type_TYPE_UUID, "UUID"},
		{"time", mapping.ByName("wkt_time"), ormpb.Type_TYPE_TIME, "Time"},
		{"enum", value.ByName("implicit_enum"), ormpb.Type_TYPE_ENUM, "Level"},
		{"nested message", mapping.ByName("v_message"), ormpb.Type_TYPE_JSON, "FieldTypeMapping_Something"},
		{"map", maps.ByName("implicit_string"), ormpb.Type_TYPE_JSON, "map[string]string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, gogen.GoType(tc.field, tc.typ, goName))
		})
	}
}

// Under editions a message field may be encoded DELIMITED, and its descriptor
// then says its kind is a group. Only the wire differs, so the Go type is the
// one a length-prefixed field has.
func TestGoTypeDelimited(t *testing.T) {
	x := require.New(t)

	fields := graphtest.File_graphtest_gotype_delimited_proto.Messages().ByName("GoTypesDelimited").Fields()
	part, prefixed := fields.ByName("part"), fields.ByName("part_prefixed")
	x.Equal(protoreflect.GroupKind, part.Kind())
	x.Equal(protoreflect.MessageKind, prefixed.Kind())

	x.Equal("GoTypesDelimited_Part", gogen.GoType(part, ormpb.Type_TYPE_GROUP, goName))
	x.Equal(gogen.GoType(prefixed, ormpb.Type_TYPE_JSON, goName), gogen.GoType(part, ormpb.Type_TYPE_JSON, goName))
	x.Equal("Time", gogen.GoType(fields.ByName("time"), ormpb.Type_TYPE_TIME, goName))
	x.Equal("map[string]GoTypesDelimited_Part", gogen.GoType(fields.ByName("parts"), ormpb.Type_TYPE_JSON, goName))
}

func TestGoTypeImportPath(t *testing.T) {
	x := require.New(t)
	id := library.File_library_user_proto.Messages().ByName("User").Fields().ByNumber(1)
	got := gogen.GoType(id, ormpb.Type_TYPE_UUID, func(v protogen.GoIdent) string {
		return string(v.GoImportPath) + "." + v.GoName
	})
	x.Equal("uuid.UUID", got)
}

// protoc-gen-go names an enum's or a message's Go type, and every generator
// writes a field of it by what GoType answers, so the two must be one name.
// protogen is asked: it is built over a file of enums and messages top-level
// and nested, named plainly and named as Go would not, and for a field of each
// GoType must answer the GoIdent protogen gives the field's enum or message.
func TestGoTypeIsProtogens(t *testing.T) {
	x := require.New(t)

	file := graphtest.File_graphtest_gotype_proto
	gen, err := protogen.Options{}.New(&pluginpb.CodeGeneratorRequest{
		FileToGenerate: []string{file.Path()},
		ProtoFile:      []*descriptorpb.FileDescriptorProto{protodesc.ToFileDescriptorProto(file)},
	})
	x.NoError(err)
	f, ok := gen.FilesByPath[file.Path()]
	x.True(ok)

	ident := func(v protogen.GoIdent) string {
		return string(v.GoImportPath) + "." + v.GoName
	}

	// Every enum and message of the file has a field in GoTypes, so none of
	// them is left unasked.
	declared := map[string]bool{}
	var walk func(ms []*protogen.Message)
	walk = func(ms []*protogen.Message) {
		for _, m := range ms {
			if m.Desc.Name() != "GoTypes" {
				declared[ident(m.GoIdent)] = false
			}
			for _, e := range m.Enums {
				declared[ident(e.GoIdent)] = false
			}
			walk(m.Messages)
		}
	}
	for _, e := range f.Enums {
		declared[ident(e.GoIdent)] = false
	}
	walk(f.Messages)

	var holder *protogen.Message
	for _, m := range f.Messages {
		if m.Desc.Name() == "GoTypes" {
			holder = m
		}
	}
	x.NotNil(holder)

	for _, field := range holder.Fields {
		var want protogen.GoIdent
		typ := ormpb.Type_TYPE_ENUM
		if field.Enum != nil {
			want = field.Enum.GoIdent
		} else {
			want = field.Message.GoIdent
			typ = ormpb.Type_TYPE_JSON
		}
		t.Run(want.GoName, func(t *testing.T) {
			require.Equal(t, ident(want), gogen.GoType(field.Desc, typ, ident))
		})
		declared[ident(want)] = true
	}
	for name, asked := range declared {
		x.True(asked, "%s has no field in GoTypes", name)
	}

	// And the names this is about are among them, as protogen gives them.
	for _, name := range []string{
		"Kind", "Chan", "MyKind", "Unit_Kind", "UnitChan", "Outer_Inner_Kind", "OuterInner_Kind",
		"Plain", "Select", "MyThing", "Unit_Part", "UnitMyPart", "Outer_Inner_Leaf", "OuterInner", "OuterInner_Leaf",
	} {
		_, ok := declared[string(f.GoImportPath)+"."+name]
		x.True(ok, name)
	}
}

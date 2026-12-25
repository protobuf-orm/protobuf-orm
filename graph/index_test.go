package graph_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/protobuf-orm/protobuf-orm/graph"
	"github.com/protobuf-orm/protobuf-orm/internal/examples/graphtest"
	"github.com/protobuf-orm/protobuf-orm/internal/examples/library"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func TestIndexValidity(t *testing.T) {
	t.Run("valid composite index resolves props in ref order", WithEntity(library.File_library_user_proto, "User", func(x *require.Assertions, g *graph.Graph, entity graph.Entity) {
		idx, ok := firstIndex(entity)
		x.True(ok)
		x.Equal("child", idx.Name())
		x.True(idx.IsUnique())
		props := slices.Collect(idx.Props())
		x.Len(props, 2)
		x.Equal(protoreflect.FieldNumber(10), props[0].Number())
		x.Equal(protoreflect.FieldNumber(5), props[1].Number())
		// Number() reports the first prop's number.
		x.Equal(protoreflect.FieldNumber(10), idx.Number())
	}))
	t.Run("index must reference at least one prop", WithGraph(func(ctx context.Context, x *require.Assertions, g *graph.Graph) {
		err := graph.Parse(ctx, g, graphtest.File_graphtest_invalid_index_no_ref_proto)
		x.Error(err)
		x.ErrorContains(err, "index must reference at least one prop")
	}))
	t.Run("ref name mismatch reports a single, clear error", WithGraph(func(ctx context.Context, x *require.Assertions, g *graph.Graph) {
		err := graph.Parse(ctx, g, graphtest.File_graphtest_invalid_index_ref_name_mismatch_proto)
		x.Error(err)
		x.ErrorContains(err, "name not matched")
		// The reference IS found by number, so it must not also be reported as
		// "reference not found" (regression: duplicate/contradictory errors).
		x.Equal(1, strings.Count(err.Error(), "name not matched"))
		x.NotContains(err.Error(), "reference not found")
	}))
	// A unique one was a message with two fields of one name, which does not
	// compile, and any other a database index over one column twice, which
	// nothing refused.
	t.Run("an index that names a prop twice is refused, unique or not", WithGraph(func(ctx context.Context, x *require.Assertions, g *graph.Graph) {
		err := graph.Parse(ctx, g, graphtest.File_graphtest_invalid_index_ref_twice_proto)
		x.Error(err)
		x.ErrorContains(err, "graphtest.IndexRefTwiceUnique.{indexes}[0(by_serial)][1(serial:2)]: the index names this prop already, at [0]: name each prop once")
		x.ErrorContains(err, "graphtest.IndexRefTwicePlain.{indexes}[0(by_serial)][2(serial:2)]: the index names this prop already, at [0]: name each prop once")
		x.NotContains(err.Error(), "product")
		x.Empty(g.Entities, "and nothing of the file is in the graph")
	}))
}

// The reference names a row by its key, by each unique field and by each
// unique index; a member's number is on the wire, and two of one number are a
// contract that does not compile. So the graph refuses them, by name, before
// any generator writes.
func TestIndexNumber(t *testing.T) {
	t.Run("an index that says no number takes its first field's", WithEntity(graphtest.File_graphtest_index_proto, "IndexNumberSaid", func(x *require.Assertions, g *graph.Graph, entity graph.Entity) {
		idx := indexNamed(x, entity, "by_ordinal")
		x.Equal(protoreflect.FieldNumber(2), idx.Number())
	}))
	t.Run("an index that says its number takes it", WithEntity(graphtest.File_graphtest_index_proto, "IndexNumberSaid", func(x *require.Assertions, g *graph.Graph, entity graph.Entity) {
		idx := indexNamed(x, entity, "by_serial")
		x.Equal(protoreflect.FieldNumber(16), idx.Number())

		// And the order of its fields is left as it was written.
		props := slices.Collect(idx.Props())
		x.Equal("product", props[0].Name())
		x.Equal("serial", props[1].Name())
	}))
	t.Run("a hidden index has no member, so it meets nothing", WithEntity(graphtest.File_graphtest_index_proto, "IndexHiddenBeginsAlike", func(x *require.Assertions, g *graph.Graph, entity graph.Entity) {
		x.Equal(indexNamed(x, entity, "by_ordinal").Number(), indexNamed(x, entity, "by_serial").Number())
	}))

	t.Run("two indexes that begin alike are refused, both named", WithGraph(func(ctx context.Context, x *require.Assertions, g *graph.Graph) {
		err := graph.Parse(ctx, g, graphtest.File_graphtest_invalid_index_begin_alike_proto)
		x.Error(err)
		x.ErrorContains(err, "graphtest.IndexBeginAlike")
		x.ErrorContains(err, `2 members of number 2, index "by_ordinal" and index "by_serial"`)
		x.ErrorContains(err, "put another field first in one of the indexes, or say its number")
		x.Empty(g.Entities, "and nothing of the file is in the graph")
	}))
	t.Run("an index that begins with a unique field is refused", WithGraph(func(ctx context.Context, x *require.Assertions, g *graph.Graph) {
		err := graph.Parse(ctx, g, graphtest.File_graphtest_invalid_index_begin_unique_field_proto)
		x.Error(err)
		x.ErrorContains(err, "graphtest.IndexBeginUniqueField")
		x.ErrorContains(err, `2 members of number 2, field "serial" and index "by_product"`)
		x.ErrorContains(err, "put another field first in the index, or say its number")
	}))
	t.Run("a number said that meets the key is refused", WithGraph(func(ctx context.Context, x *require.Assertions, g *graph.Graph) {
		err := graph.Parse(ctx, g, graphtest.File_graphtest_invalid_index_number_said_meets_proto)
		x.Error(err)
		x.ErrorContains(err, `2 members of number 1, key "id" and index "by_ordinal"`)
	}))
	t.Run("every clash of an entity is reported", WithGraph(func(ctx context.Context, x *require.Assertions, g *graph.Graph) {
		err := graph.Parse(ctx, g, graphtest.File_graphtest_invalid_index_clashes_many_proto)
		x.Error(err)
		x.ErrorContains(err, `2 members of number 2, index "by_ordinal" and index "by_lot"`)
		x.ErrorContains(err, `2 members of number 4, field "serial" and index "by_serial_lot"`)
	}))

	t.Run("a number on an index that is not unique is refused",
		refuses(graphtest.File_graphtest_invalid_index_number_not_unique_proto,
			"number says nothing about an index that is not unique"))
	t.Run("a number no field can have is refused", WithGraph(func(ctx context.Context, x *require.Assertions, g *graph.Graph) {
		err := graph.Parse(ctx, g, graphtest.File_graphtest_invalid_index_number_invalid_proto)
		x.Error(err)
		x.ErrorContains(err, "graphtest.IndexNumberZero.{indexes}[0(by_product)]: number 0 is not one a field can have")
		x.ErrorContains(err, "graphtest.IndexNumberReserved.{indexes}[0(by_product)]: number 19000 is not one a field can have")
	}))
	t.Run("a number on a hidden index is refused",
		refuses(graphtest.File_graphtest_invalid_index_number_hidden_proto,
			"graphtest.IndexNumberHidden.{indexes}[0(by_product)]: number says nothing about an index that is hidden"))
	t.Run("a number on a disabled index is refused",
		refuses(graphtest.File_graphtest_invalid_index_number_disabled_proto,
			"graphtest.IndexNumberDisabled.{indexes}[0(by_product)]: number says nothing about an index that is disabled"))
}

// `disabled` on an index says what it says on a field or a verb: the thing is
// not there. Every generator reads indexes through the graph, so the graph is
// where it is left out.
func TestIndexDisabled(t *testing.T) {
	t.Run("a disabled index is not among the indexes, nor the keys", WithEntity(graphtest.File_graphtest_index_proto, "IndexDisabled", func(x *require.Assertions, g *graph.Graph, entity graph.Entity) {
		indexes := slices.Collect(entity.Indexes())
		x.Len(indexes, 1)
		x.Equal("ordinal", slices.Collect(indexes[0].Props())[1].Name(), "the one there is the enabled one")

		keys := []string{}
		for k := range entity.Keys() {
			keys = append(keys, k.Name())
		}
		x.Equal([]string{"id", "by_ordinal"}, keys)
	}))
}

func TestIndexName(t *testing.T) {
	t.Run("two indexes of one name are refused, both named", WithGraph(func(ctx context.Context, x *require.Assertions, g *graph.Graph) {
		err := graph.Parse(ctx, g, graphtest.File_graphtest_invalid_index_name_twice_proto)
		x.Error(err)
		x.ErrorContains(err, `graphtest.IndexNameTwice.{indexes}: indexes [0] and [2] are both named "by_product": an index's name is its own, so name them otherwise`)
		x.NotContains(err.Error(), "by_serial")
	}))

	// A member of the reference is named after its index, or after its field,
	// and two of one name do not compile, whatever their numbers are.
	t.Run("an index named as the key or a unique field is refused, both named", WithGraph(func(ctx context.Context, x *require.Assertions, g *graph.Graph) {
		err := graph.Parse(ctx, g, graphtest.File_graphtest_invalid_index_name_meets_member_proto)
		x.Error(err)
		x.ErrorContains(err, `graphtest.IndexNamedAsKey: the reference would have 2 members named "id", key "id" and index "id": name the index otherwise`)
		x.ErrorContains(err, `graphtest.IndexNamedAsUniqueField: the reference would have 2 members named "serial", field "serial" and index "serial": name the index otherwise`)
		x.Empty(g.Entities, "and nothing of the file is in the graph")

		// One that meets it in number as well is told of both at once.
		x.ErrorContains(err, `graphtest.IndexNamedAndNumberedAsUniqueField: the reference would have 2 members of number 2, field "serial" and index "serial"`)
		x.Equal(2, strings.Count(err.Error(), `2 members named "serial"`))
	}))
	t.Run("an index named as a prop is not refused where they are not both members", WithEntity(graphtest.File_graphtest_index_proto, "IndexNamedAsNoMember", func(x *require.Assertions, g *graph.Graph, entity graph.Entity) {
		names := []string{}
		for idx := range entity.Indexes() {
			names = append(names, idx.Name())
		}
		x.Equal([]string{"alias", "id", "serial", "owner"}, names)
	}))

	// An index that says no name is named by the database after its columns,
	// so indexes of no name are not two of one name.
	t.Run("indexes of no name are not two of one name", WithEntity(graphtest.File_graphtest_index_proto, "IndexUnnamed", func(x *require.Assertions, g *graph.Graph, entity graph.Entity) {
		indexes := slices.Collect(entity.Indexes())
		x.Len(indexes, 3)
		for _, idx := range indexes {
			x.Empty(idx.Name())
		}

		// And the unique one, being hidden, is no member of the reference.
		x.True(indexes[2].IsUnique())
		x.True(indexes[2].IsHidden())
	}))

	// A member of the reference is named after its index, and one of no name
	// was a member of no name, which does not compile.
	t.Run("a unique index of no name that is not hidden is refused",
		refuses(graphtest.File_graphtest_invalid_index_unnamed_unique_proto,
			"graphtest.IndexUnnamedUnique.{indexes}[0()]: a unique index is a member of the reference, which is named after the index: name it, or hide it"))
}

func indexNamed(x *require.Assertions, entity graph.Entity, name string) graph.Index {
	for idx := range entity.Indexes() {
		if idx.Name() == name {
			return idx
		}
	}
	x.FailNow("index not found", name)
	return nil
}

func firstIndex(entity graph.Entity) (graph.Index, bool) {
	for idx := range entity.Indexes() {
		return idx, true
	}
	return nil, false
}

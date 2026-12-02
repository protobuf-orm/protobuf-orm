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

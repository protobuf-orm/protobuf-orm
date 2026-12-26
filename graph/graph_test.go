package graph_test

import (
	"context"
	"testing"

	"github.com/protobuf-orm/protobuf-orm/graph"
	"github.com/protobuf-orm/protobuf-orm/internal/examples/graphtest"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func WithGraph(f func(ctx context.Context, x *require.Assertions, g *graph.Graph)) func(t *testing.T) {
	return func(t *testing.T) {
		x := require.New(t)
		g := graph.NewGraph()

		f(t.Context(), x, g)
	}
}

func WithEntity(d protoreflect.FileDescriptor, name string, f func(x *require.Assertions, g *graph.Graph, entity graph.Entity)) func(t *testing.T) {
	return WithGraph(func(ctx context.Context, x *require.Assertions, g *graph.Graph) {
		err := graph.Parse(ctx, g, d)
		x.NoError(err)

		m := d.Messages().ByName(protoreflect.Name(name))
		x.NotNil(m)

		entity, ok := g.Entities[m.FullName()]
		x.True(ok)

		f(x, g, entity)
	})
}

// foreignEntity is a [graph.Entity] this package did not parse, which anyone
// can put in the exported map.
type foreignEntity struct{ graph.Entity }

func TestParseIntoGraph(t *testing.T) {
	t.Run("a message whose name is held by an entity Parse did not make is refused, by name", WithGraph(func(ctx context.Context, x *require.Assertions, g *graph.Graph) {
		held := foreignEntity{}
		g.Entities["graphtest.EntityHoldsNested"] = held

		err := graph.Parse(ctx, g, graphtest.File_graphtest_entity_nested_proto)
		x.Error(err)
		x.ErrorContains(err, "graphtest.EntityHoldsNested: the graph already has an entity of this name that Parse did not make, a graph_test.foreignEntity: take it out of the graph's Entities, or leave this file out")
		x.Equal(map[protoreflect.FullName]graph.Entity{"graphtest.EntityHoldsNested": held}, g.Entities)
	}))
	t.Run("a zero-value graph is given its map", func(t *testing.T) {
		x := require.New(t)

		g := &graph.Graph{}
		x.NoError(graph.Parse(t.Context(), g, graphtest.File_graphtest_entity_nested_proto))
		x.Contains(g.Entities, protoreflect.FullName("graphtest.EntityHoldsNested"))
	})
	t.Run("a zero-value graph can be merged into, and its clone written to", func(t *testing.T) {
		x := require.New(t)

		h := graph.NewGraph()
		h.Entities["graphtest.EntityHoldsNested"] = foreignEntity{}

		g := &graph.Graph{}
		c := g.Clone()
		x.NotPanics(func() { g.InPlaceMerge(h) })
		x.Len(g.Entities, 1)
		x.NotPanics(func() { c.Entities["graphtest.EntityHoldsNested"] = foreignEntity{} })
	})
}

package graph

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// Graph is the parsed schema model: the set of entities (keyed by their proto
// full name) resolved from one or more proto files. The zero value is an empty
// graph, given its map on the first write; [NewGraph] is one that has it
// already.
type Graph struct {
	Entities map[protoreflect.FullName]Entity
}

// NewGraph returns an empty graph ready to be populated with [Parse] or
// [ParseFiles].
func NewGraph() *Graph {
	return &Graph{
		Entities: map[protoreflect.FullName]Entity{},
	}
}

// Clone returns a shallow copy of the graph: the entity map is duplicated but
// the entity values are shared. It is used by [Parse] to stage a file's
// entities so a failed parse does not mutate the original graph. The clone has
// a map to write to even if g, a zero value, has none.
func (g *Graph) Clone() *Graph {
	h := NewGraph()
	h.InPlaceMerge(g)
	return h
}

// InPlaceMerge copies every entity from h into g, overwriting entries with the
// same name.
func (g *Graph) InPlaceMerge(h *Graph) {
	if g.Entities == nil {
		g.Entities = map[protoreflect.FullName]Entity{}
	}
	maps.Copy(g.Entities, h.Entities)
}

// Parse resolves every entity declared in the file descriptor f and merges them
// into g. Messages without the orm.message option are skipped. Parsing is
// transactional: it stages results in a clone and only merges into g if the
// whole file parses without error, so a failed Parse never leaves a partially
// built entity in g. Call Parse repeatedly to accumulate entities from several
// files (which is how cross-file relations resolve).
func Parse(ctx context.Context, g *Graph, f protoreflect.FileDescriptor) error {
	// TODO: overlay?
	g_ := g.Clone()
	errs := []error{}

	for i := 0; i < f.Messages().Len(); i++ {
		m := f.Messages().Get(i)

		v, err := parseEntity(ctx, g_, m)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s%w", m.FullName(), err))
			continue
		}
		if v == nil {
			// Not an Entity
			continue
		}

		g_.Entities[v.FullName()] = v
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	// What can only be told once every entity is whole: the entities this
	// file brought, including the ones parsed on the way to an edge's target.
	added := []*protoEntity{}
	for _, name := range slices.Sorted(maps.Keys(g_.Entities)) {
		if _, ok := g.Entities[name]; ok {
			continue
		}
		added = append(added, g_.Entities[name].(*protoEntity))
	}

	// Inverses first, since which edge holds the key is read from them. What a
	// one-to-one makes of its pair is staged, and applied only once nothing
	// below refuses the file: it may write to an entity of an earlier file.
	commits := []func(){}
	for _, v := range added {
		cs, err := v.resolveInverses()
		if err != nil {
			errs = append(errs, fmt.Errorf("%s%w", v.FullName(), err))
			continue
		}
		commits = append(commits, cs...)
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	for _, v := range added {
		for edge := range v.Edges() {
			if err := edge.(*protoEdge).checkOnDelete(); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", edge.FullName(), err))
			}
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	// Every generator writes an entity into Go by its name, so one that
	// protoc-gen-go names otherwise is refused, every one of the file at once,
	// before any generator writes something that does not compile. It is
	// asked last: what else is wrong with the file is said first.
	for _, v := range added {
		if err := v.checkGoName(); err != nil {
			errs = append(errs, fmt.Errorf("%s%w", v.FullName(), err))
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	for _, commit := range commits {
		commit()
	}

	g.InPlaceMerge(g_)
	return nil
}

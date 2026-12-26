package graph

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"

	"github.com/protobuf-orm/protobuf-orm/internal/goname"
	"github.com/protobuf-orm/protobuf-orm/internal/iters"
	"github.com/protobuf-orm/protobuf-orm/ormpb"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Entity is a schema description.
type Entity interface {
	Descriptor() protoreflect.MessageDescriptor
	Path() string
	Package() string

	FullName() protoreflect.FullName
	Name() string

	Rpcs() RpcMap
	Key() Field

	Elems() iter.Seq[Elem]
	Keys() iter.Seq[Elem]
	Props() iter.Seq[Prop]
	Fields() iter.Seq[Field]
	Edges() iter.Seq[Edge]
	Indexes() iter.Seq[Index]

	HasElems() bool
	HasProps() bool
	HasFields() bool
	HasEdges() bool
	HasIndexes() bool

	HasVersionField() bool
	GetVersionField() Field

	// HasErasedField reports whether this entity erases softly -- whether it
	// has the field that says a row is gone, rather than the row being taken
	// away. See [ormpb.ErasedOptions].
	HasErasedField() bool
	GetErasedField() Field
}

// Entity parsed from the proto message.
type protoEntity struct {
	// Proto message which this entity is based on.
	source protoreflect.MessageDescriptor

	rpcs *rpcMap

	// Proto field which represents a key.
	key     *protoField
	props   []Prop
	indexes []Index
}

func parseEntity(
	ctx context.Context,
	g *Graph,
	m protoreflect.MessageDescriptor,
) (*protoEntity, error) {
	if v, ok := g.Entities[m.FullName()]; ok {
		// The map is exported and [Entity] is an interface, so what is in it
		// may be somebody else's. Parse builds on what only its own entities
		// have, so it can neither take such a one as this message's nor put
		// its own over it.
		u, ok := v.(*protoEntity)
		if !ok {
			return nil, fmt.Errorf(": the graph already has an entity of this name that Parse did not make, a %T: take it out of the graph's Entities, or leave this file out", v)
		}
		return u, nil
	}

	opts := proto.GetExtension(m.Options(), ormpb.E_Message).(*ormpb.MessageOptions)
	if opts == nil || opts.GetDisabled() {
		return nil, nil
	}

	v := &protoEntity{
		source: m,
	}

	// Forward declaration for
	// - self-reference
	// - circular reference
	g.Entities[m.FullName()] = v

	// The forward declaration above is only valid if this entity parses
	// successfully. Remove it on every failure path (including the direct
	// returns in the key/edge validation below) so a failed parse never leaves
	// a partially-built entity behind for other entities to reference.
	committed := false
	defer func() {
		if !committed {
			delete(g.Entities, m.FullName())
		}
	}()

	errs := []error{}

	// Normalizations (marking the key unique) are collected here and applied
	// only once the whole entity has validated successfully. This is the commit
	// half of a two-phase parse: stage on failure, apply on success. What an
	// O2O makes of its pair is staged the same way, in [Parse], since it
	// mutates options that belong to another entity (the target of an edge).
	commits := []func(){}

	// Parse props.
	for i := 0; i < m.Fields().Len(); i++ {
		mf := m.Fields().Get(i)
		prop, err := parseProp(ctx, g, v, mf)
		if err != nil {
			errs = append(errs, fmt.Errorf(".%s: %w", mf.Name(), err))
			continue
		}
		if prop == nil {
			// Disabled prop.
			continue
		}

		v.props = append(v.props, prop)
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	for field := range v.Fields() {
		f := field.(*protoField)
		if !f.opts.GetKey() {
			continue
		}
		if v.key != nil {
			return nil, fmt.Errorf(": there can be only one key, found %s(%d) and %s(%d)",
				v.key.Name(), v.key.Number(),
				f.Name(), f.Number(),
			)
		}
		if f.opts.HasUnique() && !f.opts.GetUnique() {
			return nil, fmt.Errorf(".%s: key must be unique", f.Name())
		}
		if f.opts.HasNullable() && f.opts.GetNullable() {
			return nil, fmt.Errorf(".%s: key cannot be nullable", f.Name())
		}
		if f.opts.HasImmutable() && !f.opts.GetImmutable() {
			return nil, fmt.Errorf(".%s: key must be immutable", f.Name())
		}

		v.key = f
		commits = append(commits, func() {
			f.opts.SetUnique(true)
			f.opts.SetImmutable(true)
		})
	}
	if v.key == nil {
		return nil, fmt.Errorf(": no key is defined")
	}

	// At most one version field. [protoEntity.GetVersionField] answers with the
	// first, and a server stamps only the one it is given, so a second would be
	// a column frozen at whatever Add wrote while still demanding a value on
	// every patch -- a lock that always passes its own compare-and-swap.
	{
		var ver *protoField
		for field := range v.Fields() {
			f := field.(*protoField)
			if !f.IsVersion() {
				continue
			}
			if ver != nil {
				return nil, fmt.Errorf(": there can be only one version field, found %s(%d) and %s(%d)",
					ver.Name(), ver.Number(),
					f.Name(), f.Number(),
				)
			}
			ver = f
		}
	}

	// At most one erased field, for the plainer reason: it is what every read
	// of this entity is narrowed by and what Erase stamps, and neither of those
	// has anything to say about a second one. [protoEntity.GetErasedField]
	// answers with the first, so the second would be a column nothing ever
	// writes and nothing ever reads, sitting in the schema looking like it
	// means something.
	{
		var del *protoField
		for field := range v.Fields() {
			f := field.(*protoField)
			if !f.IsErased() {
				continue
			}
			if del != nil {
				return nil, fmt.Errorf(": there can be only one erased field, found %s(%d) and %s(%d)",
					del.Name(), del.Number(),
					f.Name(), f.Number(),
				)
			}
			del = f
		}
	}

	// Parse indexes.
	named := map[string][]int{}
	for i, index_opt := range opts.GetIndexes() {
		index, err := parseIndex(ctx, v, index_opt)
		if err != nil {
			errs = append(errs, fmt.Errorf("[%d(%s)]%w", i, index_opt.GetName(), err))
			continue
		}
		if index == nil {
			// Disabled index.
			continue
		}

		if name := index.Name(); name != "" {
			named[name] = append(named[name], i)
		}
		v.indexes = append(v.indexes, index)
	}
	// An index's name is what the schema's index is called and what names its
	// member and its message in the reference, so two of one name are two
	// things called the same. An index that says no name is not called the
	// same as another that says none: the database's index is named after its
	// columns, and it has no member (see parseIndex). A disabled index is not
	// there, so it meets nothing.
	for _, name := range slices.Sorted(maps.Keys(named)) {
		at := named[name]
		if len(at) < 2 {
			continue
		}
		ps := make([]string, len(at))
		for i, p := range at {
			ps[i] = fmt.Sprintf("[%d]", p)
		}
		all := "all"
		if len(at) == 2 {
			all = "both"
		}
		errs = append(errs, fmt.Errorf(": indexes %s are %s named %q: an index's name is its own, so name them otherwise",
			strings.Join(ps, " and "), all, name,
		))
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf(".{indexes}%w", errors.Join(errs...))
	}
	if err := v.checkRefMembers(); err != nil {
		return nil, err
	}

	rpcs, err := parseRpcs(ctx, g, v, opts.GetRpc())
	if err != nil {
		return nil, err
	}
	v.rpcs = rpcs

	// Validation passed; apply the staged normalizations now (see commits above).
	for _, commit := range commits {
		commit()
	}

	committed = true
	return v, nil
}

// checkRefMembers refuses an entity whose reference would have two members of
// one number, or two of one name.
//
// The reference is the message that names a row: one member for the key, one
// for each unique field, and one for each unique index that is not hidden (a
// disabled one is not among the indexes at all). A field's member takes the field's number and an index's takes
// [Index.Number], which is the number of its first field unless the index says
// one, so an index can meet a unique field or another index. It is refused
// here, as the graph is built, so that every generator fails on it the same
// way before any of them writes -- a contract written with two members of one
// number is one that cannot be read back. Every clash is reported, not the
// first.
//
// A member is named after its field or its index, so an index can meet the key
// or a unique field in name as well, whatever the numbers are, and saying a
// number does not help it. Two fields of one name are protobuf's to refuse and
// two indexes of one name are refused in parseEntity, so it is always an index
// that is told to be named otherwise. Only members are compared: an index
// named as a field that is not unique is the usual way to name an index of one
// field, and an index that is hidden or not unique has no member to meet.
//
// An edge is not counted, in number or in name, even when it is unique: it is
// never written as a member, and protoc-gen-orm-service and
// protoc-gen-orm-go refuse a unique edge themselves where they come to write
// the reference. [Entity.Keys] does yield it, but the keys are what is unique,
// not what the reference has.
//
// It runs before the key is marked unique (see the commits in parseEntity),
// so the key is counted on its own.
func (v *protoEntity) checkRefMembers() error {
	type member struct {
		what string
		elem Elem
	}
	members := map[protoreflect.FieldNumber][]member{}
	named := map[string][]member{}
	add := func(what string, e Elem) {
		members[e.Number()] = append(members[e.Number()], member{what, e})
		named[e.Name()] = append(named[e.Name()], member{what, e})
	}

	add("key", v.key)
	for f := range v.Fields() {
		if f == Field(v.key) || !f.IsUnique() {
			continue
		}
		add("field", f)
	}
	for index_ := range v.Indexes() {
		index := index_.(*protoIndex)
		if !index.IsUnique() || index.IsHidden() {
			continue
		}
		add("index", index)
	}

	errs := []error{}
	for _, n := range slices.Sorted(maps.Keys(members)) {
		ms := members[n]
		if len(ms) < 2 {
			continue
		}

		names := make([]string, len(ms))
		indexes := 0
		for i, m := range ms {
			names[i] = fmt.Sprintf("%s %q", m.what, m.elem.Name())
			if m.what == "index" {
				indexes++
			}
		}
		which := "the index"
		if indexes > 1 {
			which = "one of the indexes"
		}
		errs = append(errs, fmt.Errorf(
			": the reference would have %d members of number %d, %s: put another field first in %s, or say its number",
			len(ms), n, strings.Join(names, " and "), which,
		))
	}
	for _, name := range slices.Sorted(maps.Keys(named)) {
		ms := named[name]
		if len(ms) < 2 {
			continue
		}

		names := make([]string, len(ms))
		for i, m := range ms {
			names[i] = fmt.Sprintf("%s %q", m.what, m.elem.Name())
		}
		errs = append(errs, fmt.Errorf(
			": the reference would have %d members named %q, %s: name the index otherwise",
			len(ms), name, strings.Join(names, " and "),
		))
	}

	return errors.Join(errs...)
}

// checkGoName refuses an entity whose name is not the one protoc-gen-go gives
// its message.
//
// Every generator writes an entity into Go by its name -- the message, its
// reference, its service -- where Go knows the message by what protoc-gen-go
// called it: `message spool` is `Spool` there, so `spool` is undefined, and
// `message func` is not even Go. Such a name cannot work, so it is refused as
// the graph is built, saying the name to give. A top-level message is its own
// Go name when camel-casing leaves it as it is. A message declared in another
// is never: `Outer.Inner` is `Outer_Inner` in Go and `Inner` here. [Parse]
// reads a file's top-level messages, but an edge's target is parsed wherever
// it is declared, so such an entity can reach the graph that way, and is
// refused the same.
func (v *protoEntity) checkGoName() error {
	name := goname.Of(v.source)
	if name == v.Name() {
		return nil
	}
	// A nested message cannot be named its Go name where it stands, so it is
	// told where to stand instead.
	if _, nested := v.source.Parent().(protoreflect.MessageDescriptor); nested {
		return fmt.Errorf(": an entity is written into Go by its name, and protoc-gen-go names this message %q, which a message declared inside another is never named: declare the entity at the top of its file", name)
	}
	return fmt.Errorf(": an entity is written into Go by its name, and protoc-gen-go names this message %q: name the entity so", name)
}

// resolveInverses finds the edge each `from` names, and stages what a
// one-to-one makes of the pair.
//
// [Parse] calls it once every entity of the file and its edges are parsed, so
// that `from` finds its edge wherever each is declared. Run inside
// parseEntity, it would look at a target parsed on the way to this entity,
// whose own edges were not all there yet, and say the edge was not found.
func (v *protoEntity) resolveInverses() ([]func(), error) {
	errs := []error{}
	commits := []func(){}

	for edge_ := range v.Edges() {
		edge := edge_.(*protoEdge)
		if !edge.opts.HasFrom() {
			continue
		}

		back_ref := edge.opts.GetFrom()
		if err := (func() error {
			prop, ok := iters.Find(edge.target.Props(), func(v Prop) bool {
				return v.Number() == protoreflect.FieldNumber(back_ref.GetNumber())
			})
			if !ok {
				return fmt.Errorf("back reference not found on the target entity: %s[%d]", edge.target.FullName(), back_ref.GetNumber())
			}
			if name := string(prop.FullName().Name()); name != back_ref.GetName() {
				return fmt.Errorf("name of back reference different from the one specified: %q!=%q", back_ref.GetName(), name)
			}

			inverse, ok := prop.(*protoEdge)
			if !ok {
				return fmt.Errorf("back reference is not an edge: %s", prop.FullName())
			}

			if inverse.IsUnique() && edge.source.Cardinality() == protoreflect.Repeated {
				// Back reference is marked as unique but target has repeated cardinality.
				return fmt.Errorf("back reference is unique edge so it cannot have repeated cardinality")
			}
			if inverse.source.Cardinality() != protoreflect.Repeated && edge.source.Cardinality() != protoreflect.Repeated {
				// O2O relation.
				commits = append(commits, func() {
					inverse.opts.SetUnique(true)
					edge.opts.SetUnique(true)
				})
			}

			edge.inverse = inverse
			return nil
		})(); err != nil {
			errs = append(errs, fmt.Errorf(".%s: %w", edge.FullName().Name(), err))
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	return commits, nil
}

func (e *protoEntity) Descriptor() protoreflect.MessageDescriptor {
	return e.source
}

func (e *protoEntity) Path() string {
	return e.source.ParentFile().Path()
}

func (e *protoEntity) Package() string {
	return string(e.source.ParentFile().Package())
}

func (e *protoEntity) FullName() protoreflect.FullName {
	return e.source.FullName()
}

func (e *protoEntity) Name() string {
	return string(e.source.FullName().Name())
}

func (e *protoEntity) Rpcs() RpcMap {
	return e.rpcs
}

func (e *protoEntity) Key() Field {
	return e.key
}

func (e *protoEntity) Elems() iter.Seq[Elem] {
	return func(yield func(Elem) bool) {
		for _, v := range e.props {
			if !yield(v) {
				return
			}
		}
		for _, v := range e.indexes {
			if !yield(v) {
				return
			}
		}
	}
}

func (e *protoEntity) Keys() iter.Seq[Elem] {
	return func(yield func(Elem) bool) {
		for p := range e.Elems() {
			if p.IsUnique() {
				if !yield(p) {
					break
				}
			}
		}
	}
}

func (e *protoEntity) Props() iter.Seq[Prop] {
	return slices.Values(e.props)
}

func (e *protoEntity) Fields() iter.Seq[Field] {
	return func(yield func(Field) bool) {
		for p := range e.Props() {
			if v, ok := p.(*protoField); ok {
				if !yield(v) {
					break
				}
			}
		}
	}
}

func (e *protoEntity) Edges() iter.Seq[Edge] {
	return func(yield func(Edge) bool) {
		for p := range e.Props() {
			if v, ok := p.(*protoEdge); ok {
				if !yield(v) {
					break
				}
			}
		}
	}
}

func (e *protoEntity) Indexes() iter.Seq[Index] {
	return slices.Values(e.indexes)
}

func (e *protoEntity) HasElems() bool {
	return e.HasProps() || e.HasIndexes()
}

func (e *protoEntity) HasProps() bool {
	return len(e.props) > 0
}

func (e *protoEntity) HasFields() (ok bool) {
	if !e.HasProps() {
		return false
	}

	e.Fields()(func(_ Field) bool {
		ok = true
		return false
	})

	return
}

func (e *protoEntity) HasEdges() (ok bool) {
	if !e.HasProps() {
		return false
	}

	e.Edges()(func(_ Edge) bool {
		ok = true
		return false
	})

	return
}

func (e *protoEntity) HasIndexes() bool {
	return len(e.indexes) > 0
}

func (e *protoEntity) HasVersionField() bool {
	return e.GetVersionField() != nil
}

func (e *protoEntity) GetVersionField() Field {
	for f := range e.Fields() {
		if f.IsVersion() {
			return f
		}
	}

	return nil
}

func (e *protoEntity) HasErasedField() bool {
	return e.GetErasedField() != nil
}

func (e *protoEntity) GetErasedField() Field {
	for f := range e.Fields() {
		if f.IsErased() {
			return f
		}
	}

	return nil
}

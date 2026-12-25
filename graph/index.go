package graph

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"slices"

	"github.com/protobuf-orm/protobuf-orm/internal/iters"
	"github.com/protobuf-orm/protobuf-orm/ormpb"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/reflect/protoreflect"
)

type Index interface {
	// Entity which holds this index.
	Entity() Entity

	Name() string
	// Number is the number this index's member takes in the entity's
	// reference: the one the index says, or else the number of its first
	// field.
	Number() protoreflect.FieldNumber
	Props() iter.Seq[Prop]

	IsUnique() bool
	IsImmutable() bool
	IsHidden() bool

	// ExcludesErased reports whether this index covers only the rows that are
	// still there, which a backend writes as a partial index.
	//
	// It is true of a unique index on an entity that erases softly, unless that
	// index says `includes_erased`. The default is the point of it: a row that
	// is gone should not go on holding the name it had, or the alias of
	// something erased could never be used again -- and a schema author who has
	// to remember to ask for that is one who finds out from a caller.
	ExcludesErased() bool
}

type protoIndex struct {
	// Entity which this index is applied on.
	entity *protoEntity
	opts   *ormpb.Index

	props []Prop
}

func parseIndex(
	ctx context.Context,
	e *protoEntity,
	opts *ormpb.Index,
) (*protoIndex, error) {
	v := &protoIndex{
		entity: e,
		opts:   opts,
		props:  []Prop{},
	}

	// A disabled index is not there, as a disabled prop is not (see
	// parseProp): nil, and nothing else of it is read. The number is the one
	// thing refused on it, for the reason it is refused on a hidden index.
	if opts.GetDisabled() {
		if opts.HasNumber() {
			return nil, errors.New(": number says nothing about an index that is disabled, since it is not a member of the reference")
		}
		return nil, nil
	}

	if len(opts.GetRefs()) == 0 {
		return nil, errors.New(": index must reference at least one prop")
	}

	errs := []error{}
	// Where each prop is first named. A prop named again adds nothing to an
	// index: what the index covers and the order of it are said already. But
	// it is written again, as a second field of one name in the message that
	// names a row by the index, which does not compile, and as a second column
	// of the database's index, which nothing refuses. It is refused rather
	// than dropped, since whoever wrote it most likely meant another prop.
	at := map[protoreflect.FieldNumber]int{}
	for i, ref := range opts.GetRefs() {
		prop, ok := iters.Find(e.Props(), func(p Prop) bool {
			return int32(p.Number()) == ref.GetNumber()
		})
		if !ok {
			errs = append(errs, fmt.Errorf("[%d(%s:%d)]: reference not found", i, ref.GetName(), ref.GetNumber()))
			continue
		}
		if name := string(prop.FullName().Name()); name != ref.GetName() {
			errs = append(errs, fmt.Errorf("[%d(%s:%d)]: name not matched, expected %q but referenced prop is named %q", i, ref.GetName(), ref.GetNumber(), ref.GetName(), name))
			continue
		}
		if j, ok := at[prop.Number()]; ok {
			errs = append(errs, fmt.Errorf("[%d(%s:%d)]: the index names this prop already, at [%d]: name each prop once", i, ref.GetName(), ref.GetNumber(), j))
			continue
		}
		at[prop.Number()] = i

		v.props = append(v.props, prop)
	}

	// Refused rather than ignored, on both counts. `includes_erased` says
	// something only about a unique index of an entity that erases softly, and
	// a declaration that says nothing is a declaration somebody wrote for a
	// reason that is not going to happen.
	if opts.GetIncludesErased() {
		if !opts.GetUnique() {
			errs = append(errs, errors.New(": includes_erased says nothing about an index that is not unique"))
		} else if !e.HasErasedField() {
			errs = append(errs, errors.New(": includes_erased says nothing about an entity that has no erased field"))
		}
	}

	// The number is that of a member of the reference, which only a unique
	// index that is not hidden has, and a member is a field of a message, so it
	// is a number a field could have.
	if opts.HasNumber() {
		if !opts.GetUnique() {
			errs = append(errs, errors.New(": number says nothing about an index that is not unique, since only a unique index is a member of the reference"))
		} else if opts.GetHidden() {
			errs = append(errs, errors.New(": number says nothing about an index that is hidden, since it is not a member of the reference"))
		} else if n := protowire.Number(opts.GetNumber()); !n.IsValid() ||
			(protowire.FirstReservedNumber <= n && n <= protowire.LastReservedNumber) {
			errs = append(errs, fmt.Errorf(": number %d is not one a field can have: it is from %d to %d, and not from %d to %d",
				opts.GetNumber(),
				protowire.MinValidNumber, protowire.MaxValidNumber,
				protowire.FirstReservedNumber, protowire.LastReservedNumber,
			))
		}
	}

	// A unique index that is not hidden is a member of the reference, and a
	// member is named after its index: one of no name was written as a member
	// of no name, which does not compile. An index of no name is otherwise
	// fine, the database's being named after its columns.
	if opts.GetName() == "" && opts.GetUnique() && !opts.GetHidden() {
		errs = append(errs, errors.New(": a unique index is a member of the reference, which is named after the index: name it, or hide it"))
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return v, nil
}

func (i *protoIndex) Entity() Entity {
	return i.entity
}

func (i *protoIndex) Name() string {
	return i.opts.GetName()
}

func (i *protoIndex) Number() protoreflect.FieldNumber {
	if i.opts.HasNumber() {
		return protoreflect.FieldNumber(i.opts.GetNumber())
	}
	return i.props[0].Number()
}

func (i *protoIndex) Props() iter.Seq[Prop] {
	return slices.Values(i.props)
}

func (i *protoIndex) IsUnique() bool {
	return i.opts.GetUnique()
}

func (i *protoIndex) IsImmutable() bool {
	return i.opts.GetImmutable()
}

func (i *protoIndex) IsHidden() bool {
	return i.opts.GetHidden()
}

func (i *protoIndex) ExcludesErased() bool {
	// Only uniqueness is a problem an erased row can cause. A non-unique index
	// that goes on covering erased rows costs a little space and answers a
	// query somebody may well want -- what was there before -- so it is left
	// alone.
	if !i.IsUnique() || i.opts.GetIncludesErased() {
		return false
	}

	return i.entity.HasErasedField()
}

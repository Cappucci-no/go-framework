package model

import (
	"fmt"
	"reflect"
	"strings"
)

// Associate sets m's belongs_to or morph_to foreign key (and morph type for
// morph_to) from parent and stores a copy of parent in m's relationship field
// without writing to the database:
//
//	model.Associate(&post, "user", &user)
//	err := model.Create(ctx, &post)
//
// For a morph_to relationship, pass any model (value or pointer) whose pointer
// implements the relationship interface:
//
//	model.Associate(&comment, "commentable", &video)
//
// Associate panics if relation is not a belongs_to or morph_to relationship on
// T, or if parent is not a matching model type.
func Associate[T any](m *T, relation string, parent any) {
	s, r := parentOf[T](relation, "Associate")
	if r.kind == morphTo {
		s.associateMorph(reflect.ValueOf(m).Elem(), r, parent)
		return
	}
	related := schemaFor(r.related)
	p := reflect.ValueOf(parent)
	if p.Kind() == reflect.Pointer {
		p = p.Elem()
	}
	if p.Type() != related.model {
		panic(fmt.Sprintf("model: %s's %s is a %s, but Associate was given a %s", s.name, relation, related.model, reflect.TypeOf(parent)))
	}

	v := reflect.ValueOf(m).Elem()
	k := r.keys(s, related)
	owner := related.keyField(strings.TrimPrefix(k.remote, related.table+"."), r).Value(p)
	for owner.Kind() == reflect.Pointer && !owner.IsNil() {
		owner = owner.Elem()
	}
	foreign := s.keyField(k.local, r).Value(v)
	foreign.SetZero()
	if owner.Kind() != reflect.Pointer {
		if err := assign(foreign, owner.Interface()); err != nil {
			panic(fmt.Sprintf("model: Associate sets %s.%s to the %s's key: %v", s.name, k.local, related.name, err))
		}
	}
	copied := reflect.New(related.model)
	copied.Elem().Set(p)
	s.setRelation(v, r, copied)
}

// Associated reports whether m's belongs_to or morph_to relationship currently
// has a non-zero, non-NULL foreign key value. Associated panics if relation is
// not a belongs_to or morph_to relationship on T.
func Associated[T any](m *T, relation string) bool {
	s, r := parentOf[T](relation, "Associated")
	var column field
	if r.kind == morphTo {
		_, column = s.morphColumns(r)
	} else {
		column = s.keyField(r.keys(s, schemaFor(r.related)).local, r)
	}
	key, ok := keyValue(column.Value(reflect.ValueOf(m).Elem()))

	return ok && !reflect.ValueOf(key).IsZero()
}

// Relate sets related's foreign key (and morph type for morph_one or
// morph_many) from m's local key in memory without saving related:
//
//	err := model.Relate(&post, "comments", &comment)
//
// For join-table relationships (belongs_to_many, morph_to_many, and
// morphed_by_many), Relate is a no-op because the link lives in the join
// table. Relate returns an error if m's local key is NULL, and panics if
// relation is belongs_to, morph_to, read-only, or does not hold type R.
func Relate[T, R any](m *T, relation string, related *R) error {
	s := writeSchema[T]("Relate")
	r := s.relation(relation)
	if r.kind == belongsTo || r.kind == morphTo {
		panic(fmt.Sprintf("model: Relate sets a foreign key that refers to the %s, but %s's %s is the %s's own foreign key: use Associate", s.name, s.name, relation, s.name))
	}
	r.readOnly(s, "Relate")
	target := schemaFor(r.related)
	if reflect.TypeFor[R]() != target.model {
		panic(fmt.Sprintf("model: %s's %s are %s models, but Relate was given a %s", s.name, relation, target.model, reflect.TypeFor[R]()))
	}
	if r.kind.joined() {
		return nil
	}
	relate, err := relater[R](s, r, target, reflect.ValueOf(m).Elem(), "Relate")
	if err != nil {
		return err
	}

	return relate(related)
}

// parentOf returns T's schema and its belongs_to or morph_to relationship
// called name, which refers to a parent through T's own columns. It panics
// when the relationship is of another kind.
func parentOf[T any](name, operation string) (*schema, *relation) {
	s := writeSchema[T](operation)
	r := s.relation(name)
	if r.kind != belongsTo && r.kind != morphTo {
		panic(fmt.Sprintf("model: %s reads a foreign key of the %s, but %s's %s is a %s relationship, not belongs_to or morph_to", operation, s.name, s.name, name, r.kind))
	}

	return s, r
}

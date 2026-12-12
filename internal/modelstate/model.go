// Package modelstate shares a model's instance data with the database scanner
// and the response encoders without importing the model package.
package modelstate

import (
	"database/sql"
	"reflect"
	"slices"
	"weak"
)

// Model records which relationships Laravel loaded and which connection
// returned the row. Embed it as a value in a model struct.
type Model struct {
	pool   weak.Pointer[sql.DB] `json:"-"`
	loaded *relation            `json:"-"`
}

// The list is immutable so loading another relationship on a copy of a
// model leaves the original's loaded relationships alone.
type relation struct {
	name string
	next *relation
}

// RelationLoaded reports whether Laravel loaded the named relationship on
// this model, even if no record matched. Use the same name as in With:
//
//	if post.RelationLoaded("user") && post.User == nil {
//		// The post has no author.
//	}
//
// Assigning a field directly or loading an aggregate doesn't mark the
// relationship as loaded.
func (m Model) RelationLoaded(name string) bool {
	for r := m.loaded; r != nil; r = r.next {
		if r.name == name {
			return true
		}
	}

	return false
}

// Index returns the path to an embedded Model, or nil for a plain struct.
func Index(t reflect.Type) []int {
	if f, ok := t.FieldByName("Model"); ok && f.Anonymous && f.Type == reflect.TypeFor[Model]() {
		return f.Index
	}

	return nil
}

// A relationship may live on the outer record or on an embedded model,
// but never on an unrelated embedded struct.
func modelField(f reflect.StructField, index []int) bool {
	parent := f.Index[:len(f.Index)-1]
	return f.IsExported() && f.Tag.Get("model") != "" && len(parent) < len(index) && slices.Equal(parent, index[:len(parent)])
}

// ReadFrom records the writer pool shared by replicas and transactions,
// without keeping the database alive for the lifetime of the model.
func ReadFrom(m *Model, pool *sql.DB) {
	m.pool = weak.Make(pool)
}

// ScanInto discards relationships and aggregates when a caller reuses a
// destination for another row. Reading back a create or update on the same
// model preserves its associations.
func ScanInto(v reflect.Value, index []int, scan func() error) error {
	state, err := v.FieldByIndexErr(index)
	if err != nil || state.IsZero() {
		return scan()
	}
	key, ok := v.Type().FieldByName("ID")
	if !ok {
		return scan()
	}
	m := state.Addr().Interface().(*Model)
	persisted := m.pool != (weak.Pointer[sql.DB]{})
	id, err := v.FieldByIndexErr(key.Index)
	if err != nil || !persisted && id.IsZero() {
		return scan()
	}

	// A scan can replace the ID before a later column fails to decode.
	pool, before := m.pool, id.Interface()
	err = scan()
	if (!persisted || pool == m.pool) && reflect.DeepEqual(before, id.Interface()) {
		return err
	}

	Clear(m)
	for _, f := range reflect.VisibleFields(v.Type()) {
		if modelField(f, index) {
			v.FieldByIndex(f.Index).SetZero()
		}
	}

	return err
}

// SameConnection reports whether both records came from the same pool.
func SameConnection(a, b *Model) bool {
	return a.pool == b.pool
}

// Mark records a successful relationship load or association.
func Mark(m *Model, name string) {
	if !m.RelationLoaded(name) {
		m.loaded = &relation{name, m.loaded}
	}
}

// Clear removes the loaded relationships while preserving the connection.
func Clear(m *Model) {
	m.loaded = nil
}

package model

import (
	"fmt"
	"maps"
	"reflect"
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/db"
)

var (
	encryptedType = reflect.TypeFor[interface {
		Decrypt(*crypt.Encrypter, string) error
	}]()
	dbPkgPath = reflect.TypeFor[db.Values]().PkgPath()
)

// wrappedField returns the inner field name of a wrapper column type
// ([crypt.Encrypted] or [db.JSON]), or a pointer to one.
func wrappedField(t reflect.Type) (string, bool) {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return "", false
	}
	if reflect.PointerTo(t).Implements(encryptedType) {
		return "Value", true
	}
	if t.PkgPath() == dbPkgPath && strings.HasPrefix(t.Name(), "JSON[") {
		return "V", true
	}

	return "", false
}

// wrapping returns values with the plain value of each wrapped column
// ([crypt.Encrypted] or [db.JSON]), such as a string for a
// crypt.Encrypted[string] field or a []string for a db.JSON[[]string] field,
// in the field's type so the write encodes it.
func (s *schema) wrapping(values db.Values) (db.Values, error) {
	wrapped, cloned := values, false
	for _, f := range s.fields {
		value, ok := values[f.Column]
		if _, expr := value.(db.Expr); !ok || value == nil || expr || reflect.TypeOf(value) == f.typ {
			continue
		}
		if _, ok := wrappedField(f.typ); !ok {
			continue
		}
		filled := reflect.New(f.typ).Elem()
		if err := assign(filled, value); err != nil {
			return nil, fmt.Errorf("model: %s's %s column is a %s, which the value can't fill: %w", s.name, f.Column, f.typ, err)
		}
		if !cloned {
			wrapped, cloned = maps.Clone(values), true
		}
		wrapped[f.Column] = filled.Interface()
	}

	return wrapped, nil
}

// fillWrapped sets field, a [crypt.Encrypted] or [db.JSON], to hold the plain
// value. It reports false when field isn't a wrapper column type.
func fillWrapped(field reflect.Value, value any) (bool, error) {
	name, ok := wrappedField(field.Type())
	if !ok {
		return false, nil
	}

	return true, assign(field.FieldByName(name), value)
}

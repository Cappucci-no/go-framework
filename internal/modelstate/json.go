package modelstate

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"

	"go.laravel.com/str"
)

// JSON preserves loaded null relationships in responses, including models
// nested in slices, maps, and other models.
var JSON = json.WithMarshalers(json.MarshalToFunc(marshal))

type tracked interface{ RelationLoaded(string) bool }

var responseTypes sync.Map // reflect.Type -> *responseType

type responseType struct {
	typ    reflect.Type
	state  []int
	fields []responseField
}

type responseField struct {
	name  string
	index []int
}

func marshal(enc *jsontext.Encoder, record tracked) error {
	switch record.(type) {
	case json.Marshaler, json.MarshalerTo:
		return errors.ErrUnsupported
	}

	v := reflect.ValueOf(record).Elem()
	if v.Kind() != reflect.Struct {
		return errors.ErrUnsupported
	}
	cached, ok := responseTypes.Load(v.Type())
	if !ok {
		cached, _ = responseTypes.LoadOrStore(v.Type(), responseFor(v.Type()))
	}
	response := cached.(*responseType)
	if _, err := v.FieldByIndexErr(response.state); err != nil {
		return errors.ErrUnsupported
	}
	if !slices.ContainsFunc(response.fields, func(f responseField) bool {
		return v.FieldByIndex(f.index).IsNil() && record.RelationLoaded(f.name)
	}) {
		return errors.ErrUnsupported
	}

	out := reflect.New(response.typ).Elem()
	out.Field(0).Set(v.Addr())
	for i, relation := range response.fields {
		field := v.FieldByIndex(relation.index)
		if !field.IsNil() || record.RelationLoaded(relation.name) {
			out.Field(i + 1).Set(field.Addr())
		}
	}

	return json.MarshalEncode(enc, out.Addr().Interface())
}

// Embed the record and shadow each optional relationship with one extra
// pointer. A nil outer pointer is omitted, while a pointer to nil encodes
// as null. The encoder still applies the model's own tags and marshalers.
func responseFor(t reflect.Type) *responseType {
	index := Index(t)
	response := &responseType{state: index}
	if index == nil {
		return response
	}
	for i := range index[:len(index)-1] {
		f := t.FieldByIndex(index[:i+1])
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name != "" {
			index = index[:i+1]
			break
		}
	}
	fields := []reflect.StructField{{Name: "Model", Type: reflect.PointerTo(t), Tag: `json:",embed"`}}
	for _, f := range reflect.VisibleFields(t) {
		if !modelField(f, index) {
			continue
		}
		if f.Type.Kind() != reflect.Pointer && f.Type.Kind() != reflect.Interface {
			continue
		}
		kind, _, _ := strings.Cut(f.Tag.Get("model"), ",")
		if kind == "" || kind == "count" || strings.Contains(kind, "=") || !slices.Contains(strings.Split(f.Tag.Get("json"), ",")[1:], "omitzero") {
			continue
		}
		response.fields = append(response.fields, responseField{str.Snake(f.Name), f.Index})
		fields = append(fields, reflect.StructField{Name: f.Name, Type: reflect.PointerTo(f.Type), Tag: f.Tag})
	}
	if len(response.fields) > 0 {
		response.typ = reflect.StructOf(fields)
	}

	return response
}

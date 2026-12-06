package ollama

import (
	"fmt"
	"reflect"
	"strings"
)

// outputSchema supports plain, acyclic Go DTOs. Fields are optional by
// default because a single DTO may serve several distinct prompts. The
// schema:"required" tag marks a required field. Domain validation stays
// with the caller. Unsupported encodings fail explicitly.
func outputSchema[T any]() (map[string]any, error) {
	return typeSchema(reflect.TypeFor[T](), map[reflect.Type]bool{})
}

func typeSchema(t reflect.Type, active map[reflect.Type]bool) (map[string]any, error) {
	if active[t] {
		return nil, fmt.Errorf("ollama: recursive schema type %s", t)
	}
	active[t] = true
	defer delete(active, t)
	switch t.Kind() {
	case reflect.Pointer:
		s, err := typeSchema(t.Elem(), active)
		if err != nil {
			return nil, err
		}
		return map[string]any{"anyOf": []any{s, map[string]any{"type": "null"}}}, nil
	case reflect.Struct:
		props := map[string]any{}
		required := []string{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			tag := strings.Split(f.Tag.Get("json"), ",")
			if tag[0] == "-" {
				continue
			}
			if f.Anonymous {
				return nil, fmt.Errorf("ollama: embedded schema field %s", f.Name)
			}
			for _, option := range tag[1:] {
				if option == "string" {
					return nil, fmt.Errorf("ollama: unsupported string encoding for %s", f.Name)
				}
			}
			name := tag[0]
			if name == "" {
				name = f.Name
			}
			if _, exists := props[name]; exists {
				return nil, fmt.Errorf("ollama: duplicate schema field %s", name)
			}
			s, err := typeSchema(f.Type, active)
			if err != nil {
				return nil, err
			}
			props[name] = s
			if f.Tag.Get("schema") == "required" {
				required = append(required, name)
			}
		}
		return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}, nil
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return nil, fmt.Errorf("ollama: unsupported byte schema %s", t)
		}
		item, err := typeSchema(t.Elem(), active)
		if err != nil {
			return nil, err
		}
		s := map[string]any{"type": "array", "items": item}
		if t.Kind() == reflect.Array {
			s["minItems"], s["maxItems"] = t.Len(), t.Len()
		}
		return s, nil
	case reflect.String:
		return map[string]any{"type": "string"}, nil
	case reflect.Bool:
		return map[string]any{"type": "boolean"}, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}, nil
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}, nil
	default:
		return nil, fmt.Errorf("ollama: unsupported schema type %s", t)
	}
}

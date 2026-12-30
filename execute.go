// Port of webonyx/graphql-php 15.54.6 (MIT).
package graphqlserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"

	"github.com/vektah/gqlparser/v2/ast"
)

type execution struct {
	ctx       context.Context
	s         *Schema
	vars      Object
	remaining int
	errors    []Object
}

func (e *execution) matches(name, condition string) bool {
	if condition == "" || condition == name {
		return true
	}
	for _, candidate := range e.s.schema.PossibleTypes[condition] {
		if candidate.Name == name {
			return true
		}
	}
	return false
}

func (e *execution) included(ds ast.DirectiveList) bool {
	for _, d := range ds {
		if d.Name != "skip" && d.Name != "include" {
			continue
		}
		args, err := d.TryArgumentMap(e.vars)
		if err != nil || args["if"] == (d.Name == "skip") {
			return false
		}
	}
	return true
}

func (e *execution) collect(name string, set ast.SelectionSet) []*ast.Field {
	fields := []*ast.Field{}
	byAlias := map[string]*ast.Field{}
	seen := map[string]bool{}
	var add func(ast.SelectionSet)
	add = func(items ast.SelectionSet) {
		for _, item := range items {
			e.remaining--
			if e.remaining < 0 {
				return
			}
			switch f := item.(type) {
			case *ast.Field:
				if !e.included(f.Directives) {
					continue
				}
				if first := byAlias[f.Alias]; first != nil {
					first.SelectionSet = append(first.SelectionSet, f.SelectionSet...)
					continue
				}
				copyField := *f
				copyField.SelectionSet = slices.Clone(f.SelectionSet)
				fields = append(fields, &copyField)
				byAlias[f.Alias] = &copyField
			case *ast.FragmentSpread:
				if !seen[f.Name] && e.included(f.Directives) && e.matches(name, f.Definition.TypeCondition) {
					seen[f.Name] = true
					add(f.Definition.SelectionSet)
				}
			case *ast.InlineFragment:
				if e.included(f.Directives) && e.matches(name, f.TypeCondition) {
					add(f.SelectionSet)
				}
			}
		}
	}
	add(set)
	return fields
}

func (e *execution) report(f *ast.Field, path []any, err error) {
	if len(e.errors) >= 100 {
		return
	}
	item := Object{"message": internal, "locations": location(f.Position), "path": slices.Clone(path)}
	var public ClientError
	if errors.As(err, &public) {
		item["message"] = public.Message
		if len(public.Extensions) > 0 {
			item["extensions"] = public.Extensions
		}
	} else if e.s.opt.Debug && err != nil {
		item["extensions"] = Object{"debugMessage": err.Error()}
	}
	e.errors = append(e.errors, item)
}

func (e *execution) object(name string, parent Object, set ast.SelectionSet, path []any) (Object, bool) {
	data := Object{}
	fields := e.collect(name, set)
	if e.remaining < 0 || e.ctx.Err() != nil {
		e.errors = append(e.errors, Object{"message": limit})
		return nil, true
	}
	for _, f := range fields {
		p := append(path, f.Alias)
		if f.Name == "__typename" {
			data[f.Alias] = name
			continue
		}
		if e.remaining < 0 || e.ctx.Err() != nil {
			return nil, true
		}
		args, err := f.TryArgumentMap(e.vars)
		var value any
		if err == nil {
			resolver := e.s.opt.Resolvers[name+"."+f.Name]
			if resolver == nil {
				resolver = func(_ context.Context, field Field) (any, error) {
					if f.Name == "__type" || f.Name == "__schema" || len(name) > 1 && name[:2] == "__" {
						return e.introspect(field), nil
					}
					return parent[f.Name], nil
				}
			}
			for i := len(e.s.opt.Middleware) - 1; i >= 0; i-- {
				resolver = e.s.opt.Middleware[i](resolver)
			}
			value, err = resolver(e.ctx, Field{parent, name, f.Name, args, f.SelectionSet, e.vars})
		}
		t := f.Definition.Type
		if err != nil {
			e.report(f, p, err)
			if t.NonNull {
				return nil, true
			}
			data[f.Alias] = nil
			continue
		}
		v, bubble := e.complete(t, value, f, p)
		if bubble {
			return nil, true
		}
		data[f.Alias] = v
	}
	return data, false
}

func (e *execution) complete(t *ast.Type, v any, f *ast.Field, path []any) (any, bool) {
	e.remaining--
	if e.remaining < 0 {
		e.report(f, path, ClientError{Message: limit})
		return nil, true
	}
	if v == nil {
		if t.NonNull {
			e.report(f, path, nil)
		}
		return nil, t.NonNull
	}
	if t.Elem != nil {
		rv := reflect.ValueOf(v)
		if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
			e.report(f, path, nil)
			return nil, t.NonNull
		}
		if rv.Len() > e.remaining {
			e.report(f, path, ClientError{Message: limit})
			return nil, t.NonNull
		}
		out := make([]any, rv.Len())
		for i := range out {
			value, failed := e.complete(t.Elem, rv.Index(i).Interface(), f, append(path, i))
			if failed {
				return nil, t.NonNull
			}
			out[i] = value
		}
		return out, false
	}
	def := e.s.schema.Types[t.NamedType]
	if def.IsCompositeType() {
		obj, ok := v.(Object)
		name := def.Name
		if def.IsAbstractType() {
			name, _ = obj["__typename"].(string)
			ok = ok && name != "" && name != def.Name && e.matches(name, def.Name)
		}
		if !ok {
			e.report(f, path, nil)
			return nil, t.NonNull
		}
		data, failed := e.object(name, obj, f.SelectionSet, path)
		if failed {
			return nil, t.NonNull
		}
		return data, false
	}
	value, err := e.leaf(def, v)
	if err != nil {
		e.report(f, path, err)
		return nil, t.NonNull
	}
	return value, false
}

func (e *execution) leaf(def *ast.Definition, v any) (any, error) {
	if scalar := e.s.opt.Scalars[def.Name]; scalar != nil {
		return scalar(v)
	}
	if def.Kind == ast.Enum {
		if str, ok := v.(string); ok && def.EnumValues.ForName(str) != nil {
			return str, nil
		}
		return nil, errors.New("invalid enum value")
	}
	switch def.Name {
	case "String", "ID":
		switch v.(type) {
		case string, int, int32, int64, float64:
			return fmt.Sprint(v), nil
		case bool:
			if def.Name == "String" {
				return fmt.Sprint(v), nil
			}
		}
	case "Boolean":
		if b, ok := v.(bool); ok {
			return b, nil
		}
		if n, ok := v.(float64); ok {
			return n != 0, nil
		}
	case "Int", "Float":
		if b, ok := v.(bool); ok {
			v = 0
			if b {
				v = 1
			}
		}
		if n, err := strconv.ParseFloat(fmt.Sprint(v), 64); err == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
			if def.Name == "Float" {
				return n, nil
			}
			if n == math.Trunc(n) && n >= math.MinInt32 && n <= math.MaxInt32 {
				return int32(n), nil
			}
		}
	default:
		return v, nil
	}
	return nil, errors.New("invalid scalar value")
}

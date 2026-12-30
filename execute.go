// Port of ReferenceExecutor in webonyx/graphql-php 15.54.6 (MIT).
package graphqlserver

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Promise is a request-local deferred field. Query siblings register before Await runs.
type Promise interface {
	Await(context.Context) (any, error)
}

// Later adapts a function to Promise.
type Later func(context.Context) (any, error)

// Await runs a scheduled resolver.
func (l Later) Await(ctx context.Context) (any, error) { return l(ctx) }

type execution struct {
	ctx       context.Context
	s         *Schema
	vars      Object
	remaining int
	errors    []Object
	frags     map[string]*node
	order     map[string][]string
	mutation  bool
	meta      Object
	index     map[string]Object
}
type selected struct {
	n   *node
	key string
	set []*node
}

func label(n *node) string {
	if a := n.Child("alias"); a != nil {
		return a.Value
	}
	return name(n)
}
func (e *execution) matches(typ, cond string) bool {
	return typ == "" || cond == "" || typ == cond || slices.Contains(e.s.schema.PossibleTypes(cond), typ)
}
func (e *execution) included(n *node) bool {
	for _, d := range members(n, "directives") {
		k := name(d)
		if k != "include" && k != "skip" {
			continue
		}
		if raw(find(d, "arguments", "if").Child("value"), e.vars) == (k == "skip") {
			return false
		}
	}
	return true
}
func (e *execution) collect(typ string, set []*node) []*selected {
	fields := []*selected{}
	byKey := map[string]*selected{}
	seen := map[string]bool{}
	var add func([]*node)
	add = func(items []*node) {
		for _, f := range items {
			e.remaining--
			if e.remaining < 0 {
				return
			}
			if !e.included(f) {
				continue
			}
			if f.Kind == "Field" {
				k := label(f)
				a := byKey[k]
				if a == nil {
					a = &selected{n: f, key: k}
					byKey[k] = a
					fields = append(fields, a)
				}
				if sub := f.Child("selectionSet"); sub != nil {
					a.set = append(a.set, sub.Children...)
				}
				continue
			}
			if f.Kind == "FragmentSpread" {
				k := name(f)
				if seen[k] {
					continue
				}
				seen[k] = true
				f = e.frags[k]
			}
			if sub := f.Child("selectionSet"); sub != nil && e.matches(typ, name(f.Child("typeCondition"))) {
				add(sub.Children)
			}
		}
	}
	add(set)
	return fields
}
func (e *execution) report(f *node, path []any, err error) {
	if len(e.errors) >= 100 {
		return
	}
	item := Object{"message": internal, "locations": location(f), "path": slices.Clone(path)}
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
func (e *execution) introspect(typ string, parent Object, k string, args Object) any {
	if e.meta == nil {
		e.meta = e.s.schema.Introspection()["__schema"].(Object)
		e.index = map[string]Object{}
		for _, it := range e.meta["types"].([]Object) {
			e.index[it["name"].(string)] = it
		}
	}
	if k == "__schema" {
		return e.meta
	}
	if k == "__type" {
		key, _ := args["name"].(string)
		if o, ok := e.index[key]; ok {
			return o
		}
		return nil
	}
	if typ == "__Type" {
		if key, ok := parent["name"].(string); ok {
			parent = e.index[key]
		}
	}
	value := parent[k]
	if list, ok := value.([]Object); ok && args["includeDeprecated"] != true {
		out := []Object{}
		for _, o := range list {
			if o["isDeprecated"] != true {
				out = append(out, o)
			}
		}
		return out
	}
	return value
}
func (e *execution) resolve(typ string, parent Object, f *selected, def *node) (v any, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			err = fmt.Errorf("%v", cause)
		}
	}()
	k := name(f.n)
	args := e.args(def, f.n, "arguments", 0)
	if k == "__type" {
		args["name"] = raw(find(f.n, "arguments", "name").Child("value"), e.vars)
	}
	if strings.HasPrefix(typ, "__") || k == "__type" || k == "__schema" {
		return e.introspect(typ, parent, k, args), nil
	}
	resolver := e.s.opt.Resolvers[typ+"."+k]
	if resolver == nil {
		resolver = func(ctx context.Context, field Field) (any, error) {
			if fn, ok := parent[k].(Resolver); ok {
				return fn(ctx, field)
			}
			return parent[k], nil
		}
	}
	for i := len(e.s.opt.Middleware) - 1; i >= 0; i-- {
		resolver = e.s.opt.Middleware[i](resolver)
	}
	var projection []*node
	if len(f.set) > 0 {
		for _, sub := range e.collect("", f.set) {
			projection = append(projection, sub.n)
		}
	}
	return resolver(e.ctx, Field{parent, typ, k, args, projection, e.vars})
}
func (e *execution) object(typ string, parent Object, set []*node, path []any) (Object, bool) {
	data := Object{}
	fields := e.collect(typ, set)
	if e.remaining < 0 || e.ctx.Err() != nil {
		if len(e.errors) < 100 {
			e.errors = append(e.errors, Object{"message": limit})
		}
		return nil, true
	}
	var pending []func() bool
	for _, f := range fields {
		if e.order != nil {
			key := fmt.Sprint(path)
			e.order[key] = append(e.order[key], f.key)
		}
		k := name(f.n)
		if k == "__typename" {
			data[f.key] = typ
			continue
		}
		if e.remaining < 0 || e.ctx.Err() != nil {
			return nil, true
		}
		p := append(slices.Clone(path), f.key)
		def := find(e.s.schema.Lookup(typ), "fields", k)
		t := def.Child("type")
		if k == "__schema" || k == "__type" {
			t = &node{Kind: "NamedType", Children: []*node{{Kind: "Name", Role: "name", Value: map[string]string{"__schema": "__Schema", "__type": "__Type"}[k]}}}
		}
		if t == nil {
			continue
		}
		v, err := e.resolve(typ, parent, f, def)
		finish := func() bool {
			for {
				promise, ok := v.(Promise)
				if !ok || err != nil {
					break
				}
				e.remaining--
				if e.remaining < 0 {
					err = ClientError{Message: limit}
					break
				}
				v, err = promise.Await(e.ctx)
			}
			if err != nil {
				e.report(f.n, p, err)
				data[f.key] = nil
				return t.Kind == "NonNullType"
			}
			value, bubble := e.complete(t, v, f, p)
			data[f.key] = value
			return bubble
		}
		if _, ok := v.(Promise); ok && !(e.mutation && len(path) == 0) {
			pending = append(pending, finish)
		} else if finish() {
			return nil, true
		}
	}
	for _, finish := range pending {
		if finish() {
			return nil, true
		}
	}
	return data, false
}
func (e *execution) complete(t *node, v any, f *selected, path []any) (any, bool) {
	e.remaining--
	nonNull := t.Kind == "NonNullType"
	if nonNull {
		t = t.Child("type")
	}
	if e.remaining < 0 {
		e.report(f.n, path, ClientError{Message: limit})
		return nil, true
	}
	if v == nil {
		if nonNull {
			e.report(f.n, path, nil)
		}
		return nil, nonNull
	}
	if t.Kind == "ListType" {
		rv := reflect.ValueOf(v)
		if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
			e.report(f.n, path, nil)
			return nil, nonNull
		}
		if rv.Len() > e.remaining {
			e.report(f.n, path, ClientError{Message: limit})
			return nil, nonNull
		}
		out := make([]any, rv.Len())
		for i := range out {
			value, failed := e.complete(t.Child("type"), rv.Index(i).Interface(), f, append(path, i))
			if failed {
				return nil, nonNull
			}
			out[i] = value
		}
		return out, false
	}
	k := name(t)
	def := e.s.schema.Lookup(k)
	if def == nil {
		e.report(f.n, path, nil)
		return nil, nonNull
	}
	switch def.Value {
	case "type", "interface", "union":
		obj, ok := v.(Object)
		typ := k
		if def.Value != "type" {
			typ, _ = obj["__typename"].(string)
			ok = ok && typ != "" && typ != k && e.matches(typ, k)
		}
		if !ok {
			e.report(f.n, path, nil)
			return nil, nonNull
		}
		data, failed := e.object(typ, obj, f.set, path)
		if failed {
			return nil, nonNull
		}
		return data, false
	case "enum":
		if str, ok := v.(string); !ok || find(def, "values", str) == nil {
			e.report(f.n, path, errors.New("invalid enum value"))
			return nil, nonNull
		}
	}
	serialize := e.s.opt.Scalars[k]
	if serialize == nil {
		serialize = e.s.schema.Scalars[k].Serialize
	}
	if serialize != nil {
		value, err := serialize(normalize(k, v))
		if err != nil {
			e.report(f.n, path, err)
			return nil, nonNull
		}
		return value, false
	}
	return v, false
}

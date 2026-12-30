// Port of ReferenceExecutor in webonyx/graphql-php 15.54.6 (MIT).
package graphqlserver

import (
	"context"
	"errors"
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/validation"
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

// Policy runs before any resolver. False without an error means a private field.
type Policy func(context.Context, Field) (bool, error)
type execution struct {
	queue         []func()
	metaRemaining int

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
	locations []validation.Location
	n         *node
	key       string
	set       []*node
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
		v := find(d, "arguments", "if").Child("value")
		if v != nil && v.Kind == "Variable" && e.vars[name(v)] == nil {
			panic(argumentError{d, `Argument "if" of non-null type "Boolean!" must not be null.`})
		}
		if raw(v, e.vars) == (k == "skip") {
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
			e.spend(strings.HasPrefix(typ, "__") || strings.HasPrefix(name(f), "__"), 1)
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
				if typ != "" {
					a.locations = append(a.locations, location(f)...)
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
func (e *execution) report(f *selected, path []any, err error) {
	if len(e.errors) >= 100 {
		return
	}
	item := Object{"message": internal, "locations": f.locations, "path": slices.Clone(path)}

	var arg argumentError
	if errors.As(err, &arg) {
		item["locations"] = location(arg.at)
		err = ClientError{Message: arg.message}
	}
	var public ClientError
	if errors.As(err, &public) {
		item["message"] = public.Message
		if len(public.Extensions) > 0 {
			item["extensions"] = public.Extensions
		}
	} else {
		if err == nil {
			err = errors.New("invalid field result")
		}
		e.s.opt.Report(e.ctx, path, err)
		if e.s.opt.Debug {
			item["extensions"] = Object{"debugMessage": err.Error()}
		}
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
			if _, ok := cause.(argumentError); ok {
				err = cause.(argumentError)
			} else if cause == budgetError || cause == metaBudgetError || cause == context.Canceled || cause == context.DeadlineExceeded {
				panic(cause)
			} else {
				err = fmt.Errorf("%v", cause)
			}
		}
	}()
	k := name(f.n)
	if strings.HasPrefix(typ, "__") || strings.HasPrefix(k, "__") {
		args := Object{}
		for _, arg := range members(f.n, "arguments") {
			args[name(arg)] = raw(arg.Child("value"), e.vars)
		}
		return e.introspect(typ, parent, k, args), nil
	}
	args := e.args(def, f.n, "arguments", 0)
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
	e.account(args, 0)
	info := Field{parent, typ, k, args, projection, e.plan(name(def.Child("type")), f.set), e.vars}
	for _, policy := range e.s.opt.Policies[typ+"."+k] {
		if allow, err := policy(e.ctx, info); !allow || err != nil {
			return nil, err
		}
	}
	return resolver(e.ctx, info)
}
func (e *execution) spend(meta bool, n int) {
	budget := &e.remaining
	if meta {
		budget = &e.metaRemaining
	}
	if e.ctx != nil && e.ctx.Err() != nil {
		panic(e.ctx.Err())
	}
	if n > *budget {
		*budget = 0
		if meta {
			panic(metaBudgetError)
		}
		panic(budgetError)
	}
	*budget -= n
}
func (e *execution) flush() {
	for len(e.queue) > 0 {
		batch := e.queue
		e.queue = nil
		for _, run := range batch {
			e.spend(false, 1)
			run()
		}
	}
}
func (e *execution) object(typ string, parent Object, set []*node, path []any, bubble func()) Object {
	data := Object{}
	failed := false
	fail := func() {
		if !failed {
			failed = true
			bubble()
		}
	}
	for _, f := range e.collect(typ, set) {
		if failed {
			break
		}
		if e.order != nil {
			key := fmt.Sprint(path)
			e.order[key] = append(e.order[key], f.key)
		}
		k := name(f.n)
		if k == "__typename" {
			data[f.key] = typ
			continue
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
		e.complete(t, v, err, f, p, func(value any) { data[f.key] = value }, fail, strings.HasPrefix(typ, "__") || strings.HasPrefix(k, "__"))
		if e.mutation && len(path) == 0 {
			e.flush()
		}
	}
	return data
}
func await(ctx context.Context, p Promise) (value any, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			err = fmt.Errorf("%v", cause)
		}
	}()
	return p.Await(ctx)
}
func (e *execution) complete(t *node, v any, err error, f *selected, path []any, set func(any), bubble func(), meta bool) {
	e.spend(meta, 1)
	if promise, ok := v.(Promise); ok && err == nil {
		e.queue = append(e.queue, func() { result, err := await(e.ctx, promise); e.complete(t, result, err, f, path, set, bubble, meta) })
		return
	}
	nonNull := t.Kind == "NonNullType"
	if nonNull {
		t = t.Child("type")
	}
	failed := false
	fail := func() {
		if !failed {
			failed = true
			set(nil)
			if nonNull {
				bubble()
			}
		}
	}
	if err != nil || v == nil {
		if err != nil || nonNull {
			e.report(f, path, err)
		}
		fail()
		return
	}
	if t.Kind == "ListType" {
		rv := reflect.ValueOf(v)
		if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
			e.report(f, path, nil)
			fail()
			return
		}
		e.spend(meta, rv.Len())
		out := make([]any, rv.Len())
		set(out)
		for i := range out {
			e.complete(t.Child("type"), rv.Index(i).Interface(), nil, f, append(slices.Clone(path), i), func(value any) { out[i] = value }, fail, meta)
			if failed {
				break
			}
		}
		return
	}
	k := name(t)
	def := e.s.schema.Lookup(k)
	if def == nil {
		e.report(f, path, nil)
		fail()
		return
	}
	switch def.Value {
	case "type", "interface", "union":
		obj, ok := v.(Object)
		typ := k
		if def.Value == "type" && !ok {
			obj = Object{}
			ok = true
		}
		if def.Value != "type" {
			typ, _ = obj["__typename"].(string)
			if resolve := e.s.opt.ResolveType[k]; resolve != nil {
				typ = resolve(e.ctx, obj)
			} else if typ == "" {
				for _, candidate := range e.s.schema.PossibleTypes(k) {
					if check := e.s.opt.IsTypeOf[candidate]; check != nil && check(e.ctx, obj) {
						typ = candidate
						break
					}
				}
			}
			ok = ok && typ != "" && typ != k && e.matches(typ, k)
		}
		if check := e.s.opt.IsTypeOf[typ]; check != nil && ok {
			ok = check(e.ctx, obj)
		}
		if !ok {
			e.report(f, path, nil)
			fail()
			return
		}
		data := e.object(typ, obj, f.set, path, fail)
		if !failed {
			set(data)
		}
		return
	case "enum":
		if str, ok := v.(string); !ok || find(def, "values", str) == nil {
			e.report(f, path, errors.New("invalid enum value"))
			fail()
			return
		}
	}
	serialize := e.s.opt.Scalars[k]
	if serialize == nil {
		serialize = e.s.schema.Scalars[k].Serialize
	}
	if serialize != nil {
		value, err := serialize(normalize(k, v))
		if err != nil {
			e.report(f, path, err)
			fail()
			return
		}
		if !meta {
			e.account(value, 0)
		}
		set(value)
		return
	}
	if !meta {
		e.account(v, 0)
	}
	set(v)
}

// QueryPlan indexes selected field names after expanding fragments and directives.
type QueryPlan struct {
	// Visits counts fields and fragments before merging response keys.
	Visits   int
	Children map[string]*QueryPlan
	owners   map[string]bool
}

func (e *execution) plan(typ string, set []*node) QueryPlan {
	p := QueryPlan{}
	e.project(&p, typ, set, nil)
	return p
}
func (e *execution) project(p *QueryPlan, typ string, set []*node, parents []string) {
	for _, f := range set {
		e.spend(false, 1)
		p.Visits++
		if !e.included(f) {
			continue
		}
		if f.Kind == "Field" {
			if p.Children == nil {
				p.Children = map[string]*QueryPlan{}
			}
			k := name(f)
			child := p.Children[k]
			if child == nil {
				child = &QueryPlan{owners: map[string]bool{}}
				p.Children[k] = child
			}
			child.owners[typ] = true
			for _, p := range parents {
				child.owners[p] = true
			}
			if sub := f.Child("selectionSet"); sub != nil {
				next := name(find(e.s.schema.Lookup(typ), "fields", k).Child("type"))
				before := child.Visits
				e.project(child, next, sub.Children, nil)
				p.Visits += child.Visits - before
			}
		} else {
			if f.Kind == "FragmentSpread" {
				f = e.frags[name(f)]
			}
			next := typ
			if cond := f.Child("typeCondition"); cond != nil {
				next = name(cond)
			}
			if sub := f.Child("selectionSet"); sub != nil {
				e.project(p, next, sub.Children, append(parents, typ))
			}
		}
	}
}

// LookAhead returns the full projection for a resolver.
func (f Field) LookAhead() QueryPlan { return f.Plan }

// Has reports whether a path is requested.
func (p QueryPlan) Has(path ...string) bool {
	for _, k := range path {
		child := p.Children[k]
		if child == nil {
			return false
		}
		p = *child
	}
	return true
}
func (p QueryPlan) index(typ string, types bool) []string {
	seen := map[string]bool{}
	var walk func(QueryPlan)
	walk = func(p QueryPlan) {
		for k, child := range p.Children {
			if types {
				for owner := range child.owners {
					seen[owner] = true
				}
			} else if typ == "" || child.owners[typ] {
				seen[k] = true
			}
			walk(*child)
		}
	}
	walk(p)
	var out []string
	for k := range seen {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// ReferencedTypes returns all parent type names.
func (p QueryPlan) ReferencedTypes() []string { return p.index("", true) }

// ReferencedFields returns selected names at any depth.
func (p QueryPlan) ReferencedFields() []string { return p.index("", false) }

// HasType reports whether a parent type occurs.
func (p QueryPlan) HasType(typ string) bool { return slices.Contains(p.ReferencedTypes(), typ) }

// HasField reports whether a name occurs.
func (p QueryPlan) HasField(k string) bool { return slices.Contains(p.ReferencedFields(), k) }

// SubFields returns field names selected on the supplied type.
func (p QueryPlan) SubFields(typ string) []string { return p.index(typ, false) }

// GetFieldSelection returns direct names with true leaves at depth zero.
func (f Field) GetFieldSelection(depth int) Object { return f.Plan.fields(depth) }
func (p QueryPlan) fields(depth int) Object {
	out := Object{}
	for k, v := range p.Children {
		if depth > 0 && len(v.Children) > 0 {
			out[k] = v.fields(depth - 1)
		} else {
			out[k] = true
		}
	}
	return out
}

func (e *execution) account(v any, depth int) {
	if depth > 128 {
		panic(budgetError)
	}
	e.spend(false, 1)
	switch obj := v.(type) {
	case Object:
		for k, item := range obj {
			e.spend(false, 1+len(k)/32)
			e.account(item, depth+1)
		}
	case []any:
		for _, item := range obj {
			e.account(item, depth+1)
		}
	case string:
		e.spend(false, len(obj)/32)
	}
}

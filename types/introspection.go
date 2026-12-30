package types

import (
	_ "embed"
	"github.com/bowerbird-si/laravel-go-graphql-server/language"
	"sort"
	"sync"
)

//go:embed standard.graphql
var standardSDL string

var standard = sync.OnceValues(func() (*language.Node, *language.SyntaxError) {
	return language.Parse(standardSDL, language.Options{NoLocation: true})
})

type object = map[string]any

var kinds = map[string]string{"scalar": "SCALAR", "type": "OBJECT", "interface": "INTERFACE", "union": "UNION", "input": "INPUT_OBJECT", "enum": "ENUM"}

// Lookup includes the introspection definitions and standard scalars.
func (s *Schema) Lookup(name string) *language.Node {
	if n := s.Types[name]; n != nil && n.Value != "scalar" {
		return n
	}
	doc, _ := standard()
	for _, n := range Members(doc, "definitions") {
		if n.Value != "directive" && Name(n) == name {
			return n
		}
	}
	return s.Types[name]
}

func (s *Schema) typeNames() []string {
	order := map[string]int{}
	seq := 0
	var collect func(string, bool)
	collect = func(name string, explicit bool) {
		_, seen := order[name]
		if seen && !explicit {
			return
		}
		n := s.Lookup(name)
		if n == nil {
			return
		}
		order[name] = seq
		seq++
		if seen {
			return
		}
		for _, role := range []string{"types", "interfaces"} {
			for _, c := range Members(n, role) {
				collect(Name(c), false)
			}
		}
		for _, f := range Members(n, "fields") {
			for _, a := range Members(f, "arguments") {
				collect(Name(a.Child("type")), false)
			}
			collect(Name(f.Child("type")), false)
		}
	}
	for _, n := range s.Definitions {
		if n.Value != "schema" && n.Value != "directive" {
			collect(Name(n), true)
		}
	}
	for _, d := range s.directiveList() {
		for _, a := range Members(d, "arguments") {
			collect(Name(a.Child("type")), false)
		}
	}
	collect("__Schema", false)
	names := []string{}
	for k := range order {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool { return order[names[i]] < order[names[j]] })
	return names
}
func (s *Schema) directiveList() []*language.Node {
	list := []*language.Node{}
	for _, d := range s.Definitions {
		if d.Value == "directive" {
			list = append(list, d)
		}
	}
	doc, _ := standard()
	for _, d := range Members(doc, "definitions") {
		if d.Value == "directive" && s.Directives[Name(d)] == nil {
			list = append(list, d)
		}
	}
	return list
}
func desc(n *language.Node) any {
	if d := n.Child("description"); d != nil {
		return d.Value
	}
	return nil
}
func (s *Schema) ref(n *language.Node) any {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case "NonNullType", "ListType":
		kind := "LIST"
		if n.Kind == "NonNullType" {
			kind = "NON_NULL"
		}
		return object{"kind": kind, "name": nil, "ofType": s.ref(n.Child("type"))}
	}
	def := s.Lookup(Name(n))
	if def == nil {
		return nil
	}
	return object{"kind": kinds[def.Value], "name": Name(def), "ofType": nil}
}
func summary(n *language.Node) object {
	o := object{"name": Name(n), "description": desc(n), "isDeprecated": false, "deprecationReason": nil}
	if d := Find(n, "directives", "deprecated"); d != nil {
		o["isDeprecated"] = true
		o["deprecationReason"] = "No longer supported"
		if arg := Find(d, "arguments", "reason"); arg != nil {
			o["deprecationReason"] = arg.Child("value").Value
		}
	}
	return o
}
func (s *Schema) inputs(n *language.Node, role string) []object {
	out := []object{}
	for _, a := range Members(n, role) {
		obj := summary(a)
		obj["type"] = s.ref(a.Child("type"))
		obj["defaultValue"] = nil
		if v := a.Child("defaultValue"); v != nil {
			obj["defaultValue"] = language.Print(v)
		}
		out = append(out, obj)
	}
	return out
}
func (s *Schema) info(n *language.Node) object {
	o := object{"name": Name(n), "kind": kinds[n.Value], "description": desc(n), "specifiedByURL": nil, "isOneOf": nil, "fields": nil, "inputFields": nil, "interfaces": nil, "enumValues": nil, "possibleTypes": nil}
	if a := Find(Find(n, "directives", "specifiedBy"), "arguments", "url"); a != nil {
		o["specifiedByURL"] = a.Child("value").Value
	}
	switch n.Value {
	case "type", "interface":
		fields := []object{}
		for _, f := range Members(n, "fields") {
			obj := summary(f)
			obj["args"] = s.inputs(f, "arguments")
			obj["type"] = s.ref(f.Child("type"))
			fields = append(fields, obj)
		}
		o["fields"] = fields
		interfaces := []any{}
		for _, i := range Members(n, "interfaces") {
			interfaces = append(interfaces, s.ref(i))
		}
		o["interfaces"] = interfaces
	case "input":
		o["isOneOf"] = Find(n, "directives", "oneOf") != nil
		o["inputFields"] = s.inputs(n, "fields")
	case "enum":
		items := []object{}
		for _, v := range Members(n, "values") {
			items = append(items, summary(v))
		}
		o["enumValues"] = items
	}
	if n.Value == "interface" || n.Value == "union" {
		possible := []any{}
		for _, name := range s.PossibleTypes(Name(n)) {
			possible = append(possible, s.ref(s.Lookup(name)))
		}
		o["possibleTypes"] = possible
	}
	return o
}

// Introspection returns the full __schema data, including deprecated members.
func (s *Schema) Introspection() object {
	schema := object{"description": desc(s.SchemaNode)}
	for _, op := range []string{"query", "mutation", "subscription"} {
		schema[op+"Type"] = nil
		if name := s.Roots[op]; name != "" {
			schema[op+"Type"] = object{"name": name}
		}
	}
	types := []object{}
	for _, name := range s.typeNames() {
		types = append(types, s.info(s.Lookup(name)))
	}
	directives := []object{}
	for _, d := range s.directiveList() {
		locs := []string{}
		for _, l := range Members(d, "locations") {
			locs = append(locs, Name(l))
		}
		directives = append(directives, object{"name": Name(d), "description": desc(d), "args": s.inputs(d, "arguments"), "isRepeatable": d.Repeatable, "locations": locs})
	}
	schema["types"] = types
	schema["directives"] = directives
	return object{"__schema": schema}
}

// TypeNames returns all reachable types in GraphQL introspection order.
func (s *Schema) TypeNames() []string { return s.typeNames() }

// Directive returns a custom or standard directive definition.
func (s *Schema) Directive(name string) *language.Node {
	for _, d := range s.directiveList() {
		if Name(d) == name {
			return d
		}
	}
	return nil
}

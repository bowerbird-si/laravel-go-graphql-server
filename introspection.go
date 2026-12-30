package graphqlserver

import (
	"github.com/vektah/gqlparser/v2/ast"
	"maps"
	"slices"
	"strings"
)

func description(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func typeInfo(d *ast.Definition) any {
	if d == nil {
		return nil
	}
	obj := Object{"name": d.Name, "kind": string(d.Kind), "description": description(d.Description), "definition": d}
	if d.Kind == ast.InputObject {
		obj["isOneOf"] = d.Directives.ForName("oneOf") != nil
	}
	if directive := d.Directives.ForName("specifiedBy"); directive != nil {
		if a := directive.Arguments.ForName("url"); a != nil {
			obj["specifiedByURL"] = a.Value.Raw
		}
	}
	return obj
}
func (e *execution) typeRef(t *ast.Type) any {
	if t.NonNull {
		copyType := *t
		copyType.NonNull = false
		return Object{"kind": "NON_NULL", "ofType": e.typeRef(&copyType)}
	}
	if t.Elem != nil {
		return Object{"kind": "LIST", "ofType": e.typeRef(t.Elem)}
	}
	return typeInfo(e.s.schema.Types[t.NamedType])
}
func member(name, desc string, ds ast.DirectiveList) Object {
	d := ds.ForName("deprecated")
	o := Object{"name": name, "description": description(desc), "isDeprecated": d != nil}
	if d != nil {
		o["deprecationReason"] = "No longer supported"
		if a := d.Arguments.ForName("reason"); a != nil {
			o["deprecationReason"] = a.Value.Raw
		}
	}
	return o
}
func (e *execution) introspect(f Field) any {
	s := e.s.schema
	if f.Name == "__type" {
		name, _ := f.Arguments["name"].(string)
		return typeInfo(s.Types[name])
	}
	if f.Name == "__schema" {
		return Object{"description": description(s.Description), "queryType": typeInfo(s.Query), "mutationType": typeInfo(s.Mutation), "subscriptionType": typeInfo(s.Subscription)}
	}
	out := []Object{}
	add := func(obj Object) {
		if f.Arguments["includeDeprecated"] == true || obj["isDeprecated"] != true {
			out = append(out, obj)
		}
	}
	switch f.Name {
	case "types":
		for _, name := range slices.Sorted(maps.Keys(s.Types)) {
			add(typeInfo(s.Types[name]).(Object))
		}
	case "directives":
		for _, name := range slices.Sorted(maps.Keys(s.Directives)) {
			d := s.Directives[name]
			locations := []string{}
			for _, l := range d.Locations {
				locations = append(locations, string(l))
			}
			add(Object{"name": name, "description": description(d.Description), "isRepeatable": d.IsRepeatable, "locations": locations, "arguments": d.Arguments})
		}
	case "args":
		args, _ := f.Parent["arguments"].(ast.ArgumentDefinitionList)
		for _, a := range args {
			o := member(a.Name, a.Description, a.Directives)
			o["type"] = e.typeRef(a.Type)
			if a.DefaultValue != nil {
				o["defaultValue"] = a.DefaultValue.String()
			}
			add(o)
		}
	case "fields", "inputFields", "interfaces", "enumValues", "possibleTypes":
		d, _ := f.Parent["definition"].(*ast.Definition)
		if d == nil {
			return nil
		}
		switch f.Name {
		case "fields", "inputFields":
			if f.Name == "fields" && d.Kind != ast.Object && d.Kind != ast.Interface || f.Name == "inputFields" && d.Kind != ast.InputObject {
				return nil
			}
			for _, a := range d.Fields {
				if strings.HasPrefix(a.Name, "__") {
					continue
				}
				o := member(a.Name, a.Description, a.Directives)
				o["type"] = e.typeRef(a.Type)
				o["arguments"] = a.Arguments
				if a.DefaultValue != nil {
					o["defaultValue"] = a.DefaultValue.String()
				}
				add(o)
			}
		case "enumValues":
			if d.Kind != ast.Enum {
				return nil
			}
			for _, a := range d.EnumValues {
				add(member(a.Name, a.Description, a.Directives))
			}
		case "interfaces":
			if d.Kind != ast.Object && d.Kind != ast.Interface {
				return nil
			}
			for _, n := range d.Interfaces {
				add(typeInfo(s.Types[n]).(Object))
			}
		case "possibleTypes":
			if !d.IsAbstractType() {
				return nil
			}
			for _, a := range s.PossibleTypes[d.Name] {
				add(typeInfo(a).(Object))
			}
		}
	default:
		return f.Parent[f.Name]
	}
	return out
}

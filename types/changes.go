package types

import (
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/language"
)

// Change describes a compatibility difference in a public schema.
type Change struct {
	Type        string `json:"type"`
	Description string `json:"description"`
}

// SafeChange permits stronger output guarantees and more permissive inputs.
func SafeChange(old, next *language.Node, input bool) bool {
	if old == nil || next == nil {
		return old == next
	}
	if old.Kind == next.Kind {
		if old.Kind == "NamedType" {
			return Name(old) == Name(next)
		}
		return SafeChange(old.Child("type"), next.Child("type"), input)
	}
	if input && old.Kind == "NonNullType" {
		return SafeChange(old.Child("type"), next, true)
	}
	if !input && next.Kind == "NonNullType" {
		return SafeChange(old, next.Child("type"), false)
	}
	return false
}

var labels = map[string]string{"scalar": "a Scalar type", "type": "an Object type", "interface": "an Interface type", "union": "a Union type", "enum": "an Enum type", "input": "an Input type"}

// Changes reports breaking and dangerous changes, grouped by the PHP rule order.
func (s *Schema) Changes(next *Schema) (breaking, dangerous []Change) {
	var groups [13][]Change
	add := func(i int, kind, desc string, args ...any) {
		v := Change{kind, fmt.Sprintf(desc, args...)}
		if i < 0 {
			dangerous = append(dangerous, v)
		} else {
			groups[i] = append(groups[i], v)
		}
	}
	remaining := map[string]bool{}
	for _, name := range next.typeNames() {
		remaining[name] = true
	}
	for _, name := range s.typeNames() {
		if _, built := scalarErrors[name]; built && !remaining[name] {
			add(0, "TYPE_REMOVED", "%s was removed.", name)
		}
	}
	for _, old := range s.Definitions {
		name := Name(old)
		if old.Value == "schema" {
			continue
		}
		if old.Value == "directive" {
			d := next.Directives[name]
			if d == nil {
				add(9, "DIRECTIVE_REMOVED", "%s was removed", name)
				continue
			}
			for _, a := range Members(old, "arguments") {
				if Find(d, "arguments", Name(a)) == nil {
					add(10, "DIRECTIVE_ARG_REMOVED", "%s was removed from %s", Name(a), name)
				}
			}
			for _, a := range Members(d, "arguments") {
				if required(a) && Find(old, "arguments", Name(a)) == nil {
					add(11, "REQUIRED_DIRECTIVE_ARG_ADDED", "A required arg %s on directive %s was added", Name(a), name)
				}
			}
			for _, a := range Members(old, "locations") {
				if Find(d, "locations", Name(a)) == nil {
					add(12, "DIRECTIVE_LOCATION_REMOVED", "%s was removed from %s", Name(a), name)
				}
			}
			continue
		}
		current := next.Types[name]
		if current == nil {
			add(0, "TYPE_REMOVED", "%s was removed.", name)
			continue
		}
		if current.Value != old.Value {
			add(1, "TYPE_CHANGED_KIND", "%s changed from %s to %s.", name, labels[old.Value], labels[current.Value])
			continue
		}
		input := old.Value == "input"
		group := 2
		if input {
			group = 3
		}
		for _, f := range Members(old, "fields") {
			key := name + "." + Name(f)
			field := Find(current, "fields", Name(f))
			if field == nil {
				add(group, "FIELD_REMOVED", "%s was removed.", key)
				continue
			}
			a, b := f.Child("type"), field.Child("type")
			if !SafeChange(a, b, input) {
				add(group, "FIELD_CHANGED_KIND", "%s changed type from %s to %s.", key, language.Print(a), language.Print(b))
			}
			for _, arg := range Members(f, "arguments") {
				other := Find(field, "arguments", Name(arg))
				if other == nil {
					add(7, "ARG_REMOVED", "%s arg %s was removed", key, Name(arg))
					continue
				}
				from, to := arg.Child("type"), other.Child("type")
				if !SafeChange(from, to, true) {
					add(7, "ARG_CHANGED_KIND", "%s arg %s has changed type from %s to %s", key, Name(arg), language.Print(from), language.Print(to))
				} else if arg.Child("defaultValue") != nil && language.Print(arg.Child("defaultValue")) != language.Print(other.Child("defaultValue")) {
					add(-1, "ARG_DEFAULT_VALUE_CHANGE", "%s arg %s has changed defaultValue", key, Name(arg))
				}
			}
			for _, a := range Members(field, "arguments") {
				if Find(f, "arguments", Name(a)) == nil {
					if required(a) {
						add(7, "REQUIRED_ARG_ADDED", "A required arg %s on %s was added", Name(a), key)
					} else {
						add(-1, "OPTIONAL_ARG_ADDED", "An optional arg %s on %s was added", Name(a), key)
					}
				}
			}
		}
		if input {
			for _, f := range Members(current, "fields") {
				if Find(old, "fields", Name(f)) == nil {
					if required(f) {
						add(3, "REQUIRED_INPUT_FIELD_ADDED", "A required field %s on input type %s was added.", Name(f), name)
					} else {
						add(-1, "OPTIONAL_INPUT_FIELD_ADDED", "An optional field %s on input type %s was added.", Name(f), name)
					}
				}
			}
		}
		for _, role := range []string{"types", "values", "interfaces"} {
			for _, v := range Members(old, role) {
				if Find(current, role, Name(v)) != nil {
					continue
				}
				switch role {
				case "types":
					add(4, "TYPE_REMOVED_FROM_UNION", "%s was removed from union type %s.", Name(v), name)
				case "values":
					add(5, "VALUE_REMOVED_FROM_ENUM", "%s was removed from enum type %s.", Name(v), name)
				default:
					add(8, "IMPLEMENTED_INTERFACE_REMOVED", "%s no longer implements interface %s.", name, Name(v))
				}
			}
			for _, v := range Members(current, role) {
				if Find(old, role, Name(v)) != nil {
					continue
				}
				switch role {
				case "types":
					add(-1, "TYPE_ADDED_TO_UNION", "%s was added to union type %s.", Name(v), name)
				case "values":
					add(-1, "VALUE_ADDED_TO_ENUM", "%s was added to enum type %s.", Name(v), name)
				default:
					add(-1, "IMPLEMENTED_INTERFACE_ADDED", "%s added to interfaces implemented by %s.", Name(v), name)
				}
			}
		}
	}
	for _, group := range groups {
		breaking = append(breaking, group...)
	}
	return
}

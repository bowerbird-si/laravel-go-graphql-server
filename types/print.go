package types

import (
	"github.com/bowerbird-si/laravel-go-graphql-server/language"
	"sort"
	"strings"
)

// PrintOptions controls ordering and custom directive visibility.
type PrintOptions struct {
	SortTypes, SortFields, SortArguments, SortEnumValues, SortInputFields, IncludeAppliedDirectives bool
}

func (opt PrintOptions) prepare(s *Schema, n *language.Node) *language.Node {
	v := *n
	v.Children = nil
	if n.Role == "description" {
		v.Block = strings.Contains(n.Value, "\n") && language.Dedent("\n"+n.Value) == n.Value
	}
	for _, child := range n.Children {
		if child.Role == "directives" {
			switch Name(child) {
			case "deprecated":
				if a := Find(child, "arguments", "reason"); a != nil && a.Child("value") != nil && (a.Child("value").Value == "" || a.Child("value").Value == "No longer supported") {
					d := *child
					d.Children = []*language.Node{child.Child("name")}
					child = &d
				}
			case "specifiedBy", "oneOf":
			default:
				if !opt.IncludeAppliedDirectives {
					continue
				}
			}
		}
		v.Children = append(v.Children, opt.prepare(s, child))
	}
	for _, role := range []string{"fields", "values", "arguments"} {
		enabled := role == "fields" && ((n.Value == "input" && opt.SortInputFields) || (n.Value != "input" && opt.SortFields)) || role == "values" && opt.SortEnumValues || role == "arguments" && opt.SortArguments
		if !enabled {
			continue
		}
		items := Members(&v, role)
		sort.SliceStable(items, func(i, j int) bool { return Name(items[i]) < Name(items[j]) })
		for i, c := range v.Children {
			if c.Role == role {
				v.Children[i] = items[0]
				items = items[1:]
			}
		}
	}
	if value := v.Child("defaultValue"); value != nil {
		left := 32768
		s.fillDefault(value, Name(v.Child("type")), &left, 0)
	}
	return &v
}

// Print renders a normalized SDL schema, including the final newline.
func (s *Schema) Print(opt PrintOptions) string {
	var parts []string
	show := s.SchemaNode != nil && (s.SchemaNode.Child("description") != nil || opt.IncludeAppliedDirectives && s.SchemaNode.Child("directives") != nil)
	roots := []string{}
	for _, name := range []string{"Query", "Mutation", "Subscription"} {
		op := strings.ToLower(name)
		root := s.Roots[op]
		if root != "" {
			roots = append(roots, "  "+op+": "+root)
		}
		if root != "" && root != name || root == "" && s.Types[name] != nil {
			show = true
		}
	}
	if show {
		prefix := "schema"
		if s.SchemaNode != nil {
			if d := s.SchemaNode.Child("description"); d != nil {
				prefix = language.Print(opt.prepare(s, d)) + "\n" + prefix
			}
			if opt.IncludeAppliedDirectives {
				for _, d := range Members(s.SchemaNode, "directives") {
					prefix += " " + language.Print(d)
				}
			}
		}
		parts = append(parts, prefix+" {\n"+strings.Join(roots, "\n")+"\n}")
	}
	defs := []*language.Node{}
	for _, n := range s.Definitions {
		if n.Value == "schema" {
			continue
		}
		if n.Value == "directive" {
			parts = append(parts, language.Print(opt.prepare(s, n)))
			continue
		}
		if _, ok := scalarErrors[Name(n)]; ok || strings.HasPrefix(Name(n), "__") {
			continue
		}
		defs = append(defs, n)
	}
	if opt.SortTypes {
		sort.SliceStable(defs, func(i, j int) bool { return Name(defs[i]) < Name(defs[j]) })
	}
	for _, d := range defs {
		parts = append(parts, language.Print(opt.prepare(s, d)))
	}
	return strings.Join(parts, "\n\n") + "\n"
}

// Expand input field defaults in the printer's private copy.
func (s *Schema) fillDefault(v *language.Node, typ string, left *int, depth int) {
	if depth > 48 || *left <= 0 {
		return
	}
	*left--
	if v.Kind == "ListValue" {
		for _, item := range v.Children {
			s.fillDefault(item, typ, left, depth+1)
		}
		return
	}
	if v.Kind != "ObjectValue" {
		return
	}
	for _, f := range Members(s.Lookup(typ), "fields") {
		if *left <= 0 {
			return
		}
		field := Find(v, "fields", Name(f))
		if field == nil {
			d := f.Child("defaultValue")
			if d == nil {
				continue
			}
			copy := cloneDefault(d)
			copy.Role = "value"
			field = &language.Node{Kind: "ObjectField", Role: "fields", Children: []*language.Node{f.Child("name"), copy}}
			v.Children = append(v.Children, field)
		}
		s.fillDefault(field.Child("value"), Name(f.Child("type")), left, depth+1)
	}
}
func cloneDefault(n *language.Node) *language.Node {
	v := *n
	v.Children = nil
	for _, c := range n.Children {
		v.Children = append(v.Children, cloneDefault(c))
	}
	return &v
}

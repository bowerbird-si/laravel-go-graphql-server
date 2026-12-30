// Package validation translates webonyx/graphql-php 15.54.6 document validation (MIT).
package validation

import (
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/language"
	"github.com/bowerbird-si/laravel-go-graphql-server/types"
	"sort"
	"strings"
)

type node = language.Node

var name = types.Name
var members = types.Members
var find = types.Find
var printNode = language.Print

// Location is a one-based document coordinate.
type Location struct {
	Line   int `json:"line"`
	Column int `json:"column"`
}

// Error is a client-facing document diagnostic.
type Error struct {
	Message   string     `json:"message"`
	Locations []Location `json:"locations,omitempty"`
}

// Rule extends document validation with an application check.
type Rule func(*types.Schema, *language.Node) []Error

// Options selects rules by PHP class name. A nil rule map enables default validation.
type Options struct {
	// Remaining shares validation work across sequential batch entries.
	Remaining            *int
	FieldCost            func(string, *language.Node, int) int
	Rules                map[string]bool
	Custom               []Rule
	Depth, Complexity    int
	Variables            map[string]bool
	DisableIntrospection bool
}
type usage struct {
	variable, expected *node
	hasDefault         bool
}
type context struct {
	schema                   *types.Schema
	opt                      Options
	errors                   []Error
	fragments, directiveDefs map[string]*node
	used, visited            map[string]bool
	uses                     map[*node][]usage
	owner                    *node
	budget                   int
	compared                 map[[2]*node]bool
}

func (c *context) report(rule, msg string, nodes ...*node) {
	if c.opt.Rules != nil && !c.opt.Rules[rule] || len(c.errors) >= 100 {
		return
	}
	e := Error{Message: msg}
	for _, n := range nodes {
		if n != nil && n.Loc != nil {
			e.Locations = append(e.Locations, Location{n.Loc.Line, n.Loc.Column})
		}
	}
	c.errors = append(c.errors, e)
}
func (c *context) charge() bool {
	c.budget--
	if c.budget == 0 {
		c.errors = append(c.errors, Error{Message: "Request limit exceeded."})
	}
	return c.budget > 0 && len(c.errors) < 100
}
func label(n *node) string {
	if a := n.Child("alias"); a != nil {
		return a.Value
	}
	return name(n)
}
func composite(n *node) bool {
	return n != nil && (n.Value == "type" || n.Value == "interface" || n.Value == "union")
}
func (c *context) overlap(a, b *node) bool {
	if a == nil || b == nil || a == b || a.Value == "interface" && b.Value == "interface" {
		return true
	}
	names := map[string]bool{name(a): true}
	for _, n := range c.schema.PossibleTypes(name(a)) {
		names[n] = true
	}
	if names[name(b)] {
		return true
	}
	for _, n := range c.schema.PossibleTypes(name(b)) {
		if names[n] {
			return true
		}
	}
	return false
}
func (c *context) unique(seen map[string]*node, kind string, n *node) {
	k := name(n)
	if f := seen[k]; f != nil {
		c.report("Unique"+kind+"Names", fmt.Sprintf(`There can be only one %s named "%s".`, strings.ToLower(kind), k), f, n)
	} else {
		seen[k] = n
	}
}

// Validate visits the AST in document order. Selection limits apply independently of rule filtering.
func Validate(schema *types.Schema, doc *node, opt Options) []Error {
	c := context{compared: map[[2]*node]bool{}, schema: schema, opt: opt, errors: []Error{}, fragments: map[string]*node{}, used: map[string]bool{}, visited: map[string]bool{}, uses: map[*node][]usage{}, budget: 32768, directiveDefs: map[string]*node{}}
	if opt.Remaining != nil {
		if *opt.Remaining <= 0 {
			return []Error{{Message: "Validation budget exceeded."}}
		}
		c.budget = *opt.Remaining
		defer func() { *opt.Remaining = max(c.budget, 0) }()
	}
	ops := 0
	for _, d := range doc.Children {
		switch d.Kind {
		case "OperationDefinition":
			ops++
		case "FragmentDefinition":
			c.fragments[name(d)] = d
		default:
			if d.Kind == "DirectiveDefinition" {
				c.directiveDefs[name(d)] = d
			}
			key := fmt.Sprintf("%q", name(d))
			if d.Value == "schema" {
				key = "schema"
			}
			c.report("ExecutableDefinitions", "The "+key+" definition is not executable.", d)
		}
	}
	ends := map[*node]int{}
	operations := map[string]*node{}
	frags := map[string]*node{}
	for _, d := range doc.Children {
		if !c.charge() {
			break
		}
		c.owner = d
		switch d.Kind {
		case "OperationDefinition":
			if n := d.Child("name"); n != nil {
				c.unique(operations, "Operation", n)
			} else if ops > 1 {
				c.report("LoneAnonymousOperation", "This anonymous operation must be the only defined operation.", d)
			}
			root := schema.Lookup(schema.Roots[d.Value])
			if d.Value == "subscription" && root != nil {
				c.subscription(d, root)
			}
			c.duplicateDirectives(d)
			vars := map[string]*node{}
			for _, v := range members(d, "variableDefinitions") {
				c.unique(vars, "Variable", v.Child("variable").Child("name"))
				t := v.Child("type")
				def := schema.Lookup(name(t))
				if composite(def) {
					c.report("VariablesAreInputTypes", fmt.Sprintf(`Variable "$%s" cannot be non-input type "%s".`, name(v.Child("variable")), printNode(t)), t)
				}
				c.known(t)
				if val := v.Child("defaultValue"); val != nil {
					c.value(val, t, false)
				}
				c.duplicateDirectives(v)
				c.directives(v, "VARIABLE_DEFINITION")
			}
			c.directives(d, strings.ToUpper(d.Value))
			c.selection(d.Child("selectionSet"), root)
			ends[d] = len(c.errors)
		case "FragmentDefinition":
			cond := d.Child("typeCondition")
			def := schema.Lookup(name(cond))
			if def != nil && !composite(def) {
				c.report("FragmentsOnCompositeTypes", fmt.Sprintf(`Fragment "%s" cannot condition on non composite type "%s".`, name(d), name(cond)), cond)
			}
			c.unique(frags, "Fragment", d.Child("name"))
			c.cycles(d, map[string]int{}, nil)
			c.duplicateDirectives(d)
			c.known(cond)
			c.directives(d, "FRAGMENT_DEFINITION")
			c.selection(d.Child("selectionSet"), def)
		default:
			c.sdl(d)
		}
	}
	for i := len(doc.Children) - 1; i >= 0; i-- {
		d := doc.Children[i]
		if pos, ok := ends[d]; ok {
			before := len(c.errors)
			c.variables(d)
			c.limits(d, false)
			extra := append([]Error{}, c.errors[before:]...)
			copy(c.errors[pos+len(extra):], c.errors[pos:before])
			copy(c.errors[pos:], extra)
		}
	}
	for _, d := range doc.Children {
		if d.Kind == "FragmentDefinition" && !c.used[name(d)] {
			c.report("NoUnusedFragments", fmt.Sprintf(`Fragment "%s" is never used.`, name(d)), d)
		}
	}
	if opt.Complexity > 0 {
		for _, d := range doc.Children {
			if len(c.errors) > 0 {
				break
			}
			if d.Kind == "OperationDefinition" {
				c.limits(d, true)
			}
		}
	}
	for _, rule := range opt.Custom {
		for _, e := range rule(schema, doc) {
			if len(c.errors) >= 100 {
				break
			}
			c.errors = append(c.errors, e)
		}
	}
	return c.errors
}
func (c *context) suggest(input string, opts []string, prefix string) string {
	for _, option := range opts {
		if len(c.errors) >= 100 {
			return ""
		}
		cost := 1 + min(len(input), 256)*min(len(option), 256)/64
		c.budget -= min(cost, c.budget-1)
		if !c.charge() {
			return ""
		}
	}
	return suggest(input, opts, prefix)
}
func (c *context) known(t *node) {
	for t != nil && t.Kind != "NamedType" {
		t = t.Child("type")
	}
	if t != nil && c.schema.Lookup(name(t)) == nil {
		c.report("KnownTypeNames", fmt.Sprintf(`Unknown type "%s".`, name(t))+c.suggest(name(t), c.schema.TypeNames(), ""), t)
	}
}
func (c *context) sdl(n *node) {
	c.duplicateDirectives(n)
	if n.Kind == "NamedType" {
		c.known(n)
	}
	if n.Kind == "Directive" {
		return
	}
	loc := map[string]string{"type": "OBJECT", "interface": "INTERFACE", "scalar": "SCALAR", "input": "INPUT_OBJECT", "union": "UNION", "enum": "ENUM", "schema": "SCHEMA"}[n.Value]
	if loc == "" {
		loc = map[string]string{"FieldDefinition": "FIELD_DEFINITION", "InputValueDefinition": "INPUT_FIELD_DEFINITION", "EnumValueDefinition": "ENUM_VALUE"}[n.Kind]
	}
	c.directives(n, loc)
	for _, child := range n.Children {
		if child.Role != "directives" {
			c.sdl(child)
		}
	}
}
func (c *context) selection(set, parent *node) { c.selectSet(set, parent, false) }
func (c *context) selectSet(set, parent *node, inline bool) {
	if set == nil || !c.charge() {
		return
	}
	if !inline {
		c.conflicts(set, parent)
	}
	for _, f := range set.Children {
		if !c.charge() {
			return
		}
		switch f.Kind {
		case "Field":
			var def, out *node
			if composite(parent) {
				def = find(parent, "fields", name(f))
				if def != nil {
					out = c.schema.Lookup(name(def.Child("type")))
				} else if name(f) == "__typename" {
					out = c.schema.Lookup("String")
				} else if name(parent) == c.schema.Roots["query"] && (name(f) == "__schema" || name(f) == "__type") {
					out = c.schema.Lookup(map[string]string{"__schema": "__Schema", "__type": "__Type"}[name(f)])
					if c.opt.DisableIntrospection {
						c.report("DisableIntrospection", "GraphQL introspection is not allowed, but the query contained __schema or __type", f)
					}
				} else {
					c.unknownField(parent, f)
				}
			}
			sub := f.Child("selectionSet")
			if out != nil {
				text := printNode(def.Child("type"))
				if def == nil {
					text = map[string]string{"__typename": "String!", "__schema": "__Schema!", "__type": "__Type"}[name(f)]
				}
				if composite(out) && sub == nil {
					c.report("ScalarLeafs", fmt.Sprintf(`Field "%s" of type "%s" must have a sub selection.`, name(f), text), f)
				}
				if !composite(out) && sub != nil {
					c.report("ScalarLeafs", fmt.Sprintf(`Field "%s" of type "%s" must not have a sub selection.`, name(f), text), sub)
				}
			}
			c.duplicateDirectives(f)
			c.arguments(f, def, parent)
			c.directives(f, "FIELD")
			c.selection(sub, out)
			c.required(f, def)
		case "FragmentSpread", "InlineFragment":
			loc := "INLINE_FRAGMENT"
			cond := f.Child("typeCondition")
			prefix := "Fragment"
			if f.Kind == "FragmentSpread" {
				loc = "FRAGMENT_SPREAD"
				frag := c.fragments[name(f)]
				cond = frag.Child("typeCondition")
				prefix += fmt.Sprintf(` "%s"`, name(f))
				if frag == nil {
					c.report("KnownFragmentNames", fmt.Sprintf(`Unknown fragment "%s".`, name(f)), f.Child("name"))
				}
			}
			out := parent
			if cond != nil {
				out = c.schema.Lookup(name(cond))
				if loc == "INLINE_FRAGMENT" && out != nil && !composite(out) {
					c.report("FragmentsOnCompositeTypes", fmt.Sprintf(`Fragment cannot condition on non composite type "%s".`, name(cond)), cond)
				}
				if composite(parent) && composite(out) && !c.overlap(parent, out) {
					c.report("PossibleFragmentSpreads", fmt.Sprintf(`%s cannot be spread here as objects of type "%s" can never be of type "%s".`, prefix, name(parent), name(out)), f)
				}
			}
			c.duplicateDirectives(f)
			if loc == "INLINE_FRAGMENT" {
				c.known(cond)
			}
			c.directives(f, loc)
			c.selectSet(f.Child("selectionSet"), out, true)
		}
	}
}
func (c *context) unknownField(parent, f *node) {
	msg := fmt.Sprintf(`Cannot query field "%s" on type "%s".`, name(f), name(parent))
	objects, interfaces := []string{}, []string{}
	count := map[string]int{}
	for _, k := range c.schema.PossibleTypes(name(parent)) {
		n := c.schema.Lookup(k)
		if find(n, "fields", name(f)) == nil {
			continue
		}
		objects = append(objects, k)
		for _, i := range members(n, "interfaces") {
			if find(c.schema.Lookup(name(i)), "fields", name(f)) != nil {
				if count[name(i)] == 0 {
					interfaces = append(interfaces, name(i))
				}
				count[name(i)]++
			}
		}
	}
	sort.SliceStable(interfaces, func(i, j int) bool { return count[interfaces[i]] > count[interfaces[j]] })
	if len(objects) > 0 {
		msg += " Did you mean to use an inline fragment on " + quoted(append(interfaces, objects...)) + "?"
	} else {
		msg += c.suggest(name(f), names(parent, "fields"), "")
	}
	c.report("FieldsOnCorrectType", msg, f)
}

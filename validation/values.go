package validation

import (
	"fmt"
	"sort"
	"strings"
)

func names(n *node, role string) []string {
	var out []string
	for _, v := range members(n, role) {
		out = append(out, name(v))
	}
	return out
}
func quoted(items []string) string {
	q := []string{}
	for _, s := range items[:min(len(items), 5)] {
		q = append(q, `"`+s+`"`)
	}
	if len(q) < 3 {
		return strings.Join(q, " or ")
	}
	return strings.Join(q[:len(q)-1], ", ") + ", or " + q[len(q)-1]
}
func distance(a, b string) int {
	a = strings.ToLower(a)
	b = strings.ToLower(b)
	if a == b {
		return 1
	}
	if len(a) > 256 || len(b) > 256 {
		return 100000
	}
	x, y, z := make([]int, len(b)+1), make([]int, len(b)+1), make([]int, len(b)+1)
	for i := range y {
		y[i] = i
	}
	for i := 1; i <= len(a); i++ {
		z[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			z[j] = min(y[j]+1, z[j-1]+1, y[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				z[j] = min(z[j], x[j-2]+1)
			}
		}
		x, y, z = y, z, x
	}
	return y[len(b)]
}
func suggest(input string, options []string, prefix string) string {
	if len(input) > 256 {
		return ""
	}
	scores := map[string]int{}
	var good []string
	for _, s := range options {
		if d := distance(input, s); d <= len(input)*2/5+1 {
			good = append(good, s)
			scores[s] = d
		}
	}
	if len(good) == 0 {
		return ""
	}
	sort.Slice(good, func(i, j int) bool {
		a, b := good[i], good[j]
		if scores[a] == scores[b] {
			return a < b
		}
		return scores[a] < scores[b]
	})
	return " Did you mean " + prefix + quoted(good) + "?"
}
func (c *context) directive(k string) *node {
	if n := c.directiveDefs[k]; n != nil {
		return n
	}
	return c.schema.Directive(k)
}
func (c *context) duplicateDirectives(n *node) {
	seen := map[string]*node{}
	for _, d := range members(n, "directives") {
		k := name(d)
		if def := c.directive(k); def != nil && !def.Repeatable {
			if prev := seen[k]; prev != nil {
				c.report("UniqueDirectivesPerLocation", fmt.Sprintf(`The directive "%s" can only be used once at this location.`, k), prev, d)
			} else {
				seen[k] = d
			}
		}
	}
}
func (c *context) directives(n *node, location string) {
	for _, d := range members(n, "directives") {
		k := name(d)
		def := c.directive(k)
		if def == nil {
			c.report("KnownDirectives", fmt.Sprintf(`Unknown directive "@%s".`, k), d)
		} else if location != "" && find(def, "locations", location) == nil {
			c.report("KnownDirectives", fmt.Sprintf(`Directive "%s" may not be used on "%s".`, k, location), d)
		}
		c.arguments(d, def, nil)
		c.required(d, def)
	}
}
func (c *context) arguments(n, def, parent *node) {
	args := members(n, "arguments")
	seen := map[string]*node{}
	unknown := func(a *node) {
		if def == nil || find(def, "arguments", name(a)) != nil {
			return
		}
		dest := fmt.Sprintf(`field "%s" of type "%s"`, name(n), name(parent))
		if n.Kind == "Directive" {
			dest = fmt.Sprintf(`directive "@%s"`, name(n))
		}
		hint := ""
		if n.Kind != "Directive" || c.directiveDefs[name(n)] == nil {
			hint = c.suggest(name(a), names(def, "arguments"), "")
		}
		c.report("KnownArgumentNames", fmt.Sprintf(`Unknown argument "%s" on %s.`, name(a), dest)+hint, a)
	}
	if n.Kind == "Directive" {
		for _, a := range args {
			unknown(a)
		}
	}
	for _, a := range args {
		if n.Kind != "Directive" {
			unknown(a)
		}
		c.unique(seen, "Argument", a.Child("name"))
		decl := find(def, "arguments", name(a))
		c.value(a.Child("value"), decl.Child("type"), decl.Child("defaultValue") != nil)
	}
}
func (c *context) required(n, def *node) {
	for _, arg := range members(def, "arguments") {
		if required(arg) && find(n, "arguments", name(arg)) == nil {
			prefix := fmt.Sprintf(`Field "%s"`, name(n))
			if n.Kind == "Directive" {
				prefix = fmt.Sprintf(`Directive "@%s"`, name(n))
			}
			c.report("ProvidedRequiredArguments", fmt.Sprintf(`%s argument "%s" of type "%s" is required but not provided.`, prefix, name(arg), printNode(arg.Child("type"))), n)
		}
	}
}
func (c *context) value(v, t *node, hasDefault bool) {
	if v == nil || !c.charge() {
		return
	}
	if v.Kind == "Variable" {
		c.uses[c.owner] = append(c.uses[c.owner], usage{v, t, hasDefault})
		return
	}
	expected := printNode(t)
	invalid := func() {
		c.report("ValuesOfCorrectType", fmt.Sprintf(`Expected value of type "%s", found %s.`, expected, printNode(v)), v)
	}
	if v.Kind == "NullValue" {
		if t != nil && t.Kind == "NonNullType" {
			invalid()
		}
		return
	}
	if t != nil && t.Kind == "NonNullType" {
		t = t.Child("type")
	}
	if t != nil && t.Kind == "ListType" {
		if v.Kind == "ListValue" {
			for _, a := range v.Children {
				c.value(a, t.Child("type"), false)
			}
		} else {
			c.value(v, t.Child("type"), false)
		}
		return
	}
	def := c.schema.Lookup(name(t))
	if def != nil && def.Value == "scalar" {
		if s, ok := c.schema.Scalars[name(t)]; ok && s.ParseLiteral != nil {
			if _, e := s.ParseLiteral(v); e != nil {
				msg := e.Error()
				if !strings.Contains(msg, " cannot represent ") {
					msg = fmt.Sprintf(`Expected value of type "%s", found %s; %s`, expected, printNode(v), msg)
				}
				c.report("ValuesOfCorrectType", msg, v)
			}
		}
	} else if def != nil && def.Value == "enum" {
		opts := names(def, "values")
		if v.Kind != "EnumValue" {
			c.report("ValuesOfCorrectType", fmt.Sprintf(`Enum "%s" cannot represent non-enum value: %s.`, name(t), printNode(v))+c.suggest(printNode(v), opts, "the enum value "), v)
		} else if find(def, "values", v.Value) == nil {
			found := false
			for _, k := range opts {
				if k == v.Value {
					found = true
				}
			}
			if !found {
				c.report("ValuesOfCorrectType", fmt.Sprintf(`Value "%s" does not exist in "%s" enum.`, v.Value, name(t))+c.suggest(v.Value, opts, "the enum value "), v)
			}
		}
	} else if def != nil && v.Kind != "ObjectValue" {
		expected = name(t)
		invalid()
	}
	if v.Kind == "ListValue" {
		for _, item := range v.Children {
			if item.Kind == "Variable" {
				c.value(item, t, false)
			} else {
				c.value(item, nil, false)
			}
		}
	}
	if v.Kind != "ObjectValue" {
		return
	}
	if def != nil && def.Value == "input" {
		for _, f := range members(def, "fields") {
			if required(f) && find(v, "fields", name(f)) == nil {
				c.report("ValuesOfCorrectType", fmt.Sprintf("Field %s.%s of required type %s was not provided.", name(t), name(f), printNode(f.Child("type"))), v)
			}
		}
		if find(def, "directives", "oneOf") != nil {
			if len(v.Children) != 1 {
				suffix := "."
				if len(v.Children) > 1 {
					suffix = fmt.Sprintf(", but %d fields were provided.", len(v.Children))
				}
				c.report("OneOfInputObjectsRule", fmt.Sprintf("OneOf input object '%s' must specify exactly one field%s", name(t), suffix), v)
			} else if f := v.Children[0]; f.Child("value").Kind == "NullValue" {
				c.report("OneOfInputObjectsRule", fmt.Sprintf("OneOf input object '%s' field '%s' must be non-null.", name(t), name(f)), v)
			}
		}
	}
	seen := map[string]*node{}
	for _, f := range v.Children {
		k := name(f)
		decl := find(def, "fields", k)
		if def != nil && def.Value == "input" && decl == nil {
			c.report("ValuesOfCorrectType", fmt.Sprintf(`Field "%s" is not defined by type "%s".`, k, name(t))+c.suggest(k, names(def, "fields"), ""), f)
		}
		if prev := seen[k]; prev != nil {
			c.report("UniqueInputFieldNames", fmt.Sprintf(`There can be only one input field named "%s".`, k), prev, f.Child("name"))
		} else {
			seen[k] = f.Child("name")
		}
		c.value(f.Child("value"), decl.Child("type"), decl.Child("defaultValue") != nil)
	}
}
func required(n *node) bool {
	return n.Child("type").Kind == "NonNullType" && n.Child("defaultValue") == nil
}

// Suggest formats spelling suggestions using the same ordering as document validation.
func Suggest(input string, def *node, role, prefix string) string {
	return suggest(input, names(def, role), prefix)
}

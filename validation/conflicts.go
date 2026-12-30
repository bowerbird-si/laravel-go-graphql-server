package validation

import (
	"fmt"
	"strings"
)

type field struct{ n, parent, typ *node }

type fieldMap struct {
	keys, spreads []string
	groups        map[string][]field
}

func (c *context) fields(set, parent *node) *fieldMap {
	out := &fieldMap{groups: map[string][]field{}}
	seen := map[string]bool{}
	var walk func(*node, *node)
	walk = func(s, p *node) {
		if s == nil {
			return
		}
		for _, f := range s.Children {
			if !c.charge() {
				return
			}
			switch f.Kind {
			case "FragmentSpread":
				if !seen[name(f)] {
					seen[name(f)] = true
					out.spreads = append(out.spreads, name(f))
				}
			case "InlineFragment":
				typ := p
				if cond := f.Child("typeCondition"); cond != nil {
					typ = c.schema.Lookup(name(cond))
				}
				walk(f.Child("selectionSet"), typ)
			case "Field":
				k := label(f)
				if out.groups[k] == nil {
					out.keys = append(out.keys, k)
				}
				out.groups[k] = append(out.groups[k], field{f, p, find(p, "fields", name(f)).Child("type")})
			}
		}
	}
	walk(set, parent)
	for _, k := range out.keys {
		group := out.groups[k]
		if len(group) < 2 {
			continue
		}
		unique := map[string]bool{}
		items := group[:0]
		for _, f := range group {
			var key strings.Builder
			key.WriteString(name(f.parent) + "." + name(f.n))
			for _, a := range members(f.n, "arguments") {
				key.WriteString(":" + name(a) + "=" + printNode(a.Child("value")))
			}
			if sub := f.n.Child("selectionSet"); sub != nil {
				key.WriteString(printNode(sub))
			}
			if !unique[key.String()] {
				unique[key.String()] = true
				items = append(items, f)
			}
		}
		out.groups[k] = items
	}
	return out
}

type pairVisitor func(field, field)

func (c *context) between(a, b *fieldMap, visit pairVisitor) {
	for _, key := range a.keys {
		for i, x := range a.groups[key] {
			for j, y := range b.groups[key] {
				if a == b && j <= i {
					continue
				}
				if !c.charge() {
					return
				}
				visit(x, y)
			}
		}
	}
}
func (c *context) fragmentFields(f *node) *fieldMap {
	return c.fields(f.Child("selectionSet"), c.schema.Lookup(name(f.Child("typeCondition"))))
}
func (c *context) against(a *fieldMap, k string, seen map[string]bool, visit pairVisitor) {
	f := c.fragments[k]
	if f == nil || seen[k] || !c.charge() {
		return
	}
	seen[k] = true
	b := c.fragmentFields(f)
	if len(a.keys) == 0 {
		return
	}
	first := a.keys[0]
	if len(b.keys) > 0 && b.keys[0] == first && a.groups[first][0].n == b.groups[first][0].n {
		return
	}
	c.between(a, b, visit)
	for _, key := range b.spreads {
		c.against(a, key, seen, visit)
	}
}
func (c *context) pair(x, y string, exclusive bool, visit pairVisitor) {
	a, b := c.fragments[x], c.fragments[y]
	if a == nil || b == nil || a == b || !c.charge() {
		return
	}
	if was, ok := c.compared[[2]*node{a, b}]; ok && (!was || exclusive) {
		return
	}
	c.compared[[2]*node{a, b}] = exclusive
	c.compared[[2]*node{b, a}] = exclusive
	left, right := c.fragmentFields(a), c.fragmentFields(b)
	c.between(left, right, visit)
	for _, k := range right.spreads {
		c.pair(x, k, exclusive, visit)
	}
	for _, k := range left.spreads {
		c.pair(k, y, exclusive, visit)
	}
}
func (c *context) eachPair(a, b *fieldMap, exclusive bool, visit pairVisitor) {
	c.between(a, b, visit)
	seen := map[string]bool{}
	if a == b {
		for i, x := range a.spreads {
			c.against(a, x, seen, visit)
			for _, y := range a.spreads[i+1:] {
				c.pair(x, y, exclusive, visit)
			}
		}
		return
	}
	for _, y := range b.spreads {
		c.against(a, y, seen, visit)
	}
	seen = map[string]bool{}
	for _, x := range a.spreads {
		c.against(b, x, seen, visit)
	}
	for _, x := range a.spreads {
		for _, y := range b.spreads {
			c.pair(x, y, exclusive, visit)
		}
	}
}
func (c *context) conflicts(set, parent *node) {
	group := c.fields(set, parent)
	c.eachPair(group, group, false, func(a, b field) {
		why, x, y := c.compare(a, b, false, 0)
		if why != "" {
			c.report("OverlappingFieldsCanBeMerged", fmt.Sprintf(`Fields "%s" conflict because %s. Use different aliases on the fields to fetch both if this was intentional.`, label(a.n), why), append(x, y...)...)
		}
	})
}
func (c *context) typeConflict(a, b *node) bool {
	if a == nil || b == nil {
		return false
	}
	if a.Kind != b.Kind {
		return true
	}
	if a.Kind != "NamedType" {
		return c.typeConflict(a.Child("type"), b.Child("type"))
	}
	return name(a) != name(b) && (!composite(c.schema.Lookup(name(a))) || !composite(c.schema.Lookup(name(b))))
}
func (c *context) compare(a, b field, exclusive bool, depth int) (string, []*node, []*node) {
	if depth > 48 || a.n == b.n {
		return "", nil, nil
	}
	x, y := []*node{a.n}, []*node{b.n}
	exclusive = exclusive || a.parent != nil && b.parent != nil && a.parent != b.parent && a.parent.Value == "type" && b.parent.Value == "type"
	if !exclusive {
		if name(a.n) != name(b.n) {
			return name(a.n) + " and " + name(b.n) + " are different fields", x, y
		}
		args := members(a.n, "arguments")
		if len(args) != len(members(b.n, "arguments")) {
			return "they have differing arguments", x, y
		}
		index := map[string]*node{}
		for _, other := range members(b.n, "arguments") {
			if !c.charge() {
				return "", nil, nil
			}
			index[name(other)] = other
		}
		for _, arg := range args {
			if printNode(arg.Child("value")) != printNode(index[name(arg)].Child("value")) {
				return "they have differing arguments", x, y
			}
		}
	}
	if c.typeConflict(a.typ, b.typ) {
		return "they return conflicting types " + printNode(a.typ) + " and " + printNode(b.typ), x, y
	}
	if a.n.Child("selectionSet") == nil || b.n.Child("selectionSet") == nil {
		return "", nil, nil
	}
	left := c.fields(a.n.Child("selectionSet"), c.schema.Lookup(name(a.typ)))
	right := c.fields(b.n.Child("selectionSet"), c.schema.Lookup(name(b.typ)))
	msg := ""
	c.eachPair(left, right, exclusive, func(f, g field) {
		why, u, v := c.compare(f, g, exclusive, depth+1)
		if why == "" {
			return
		}
		if len(msg) <= 1000 {
			if msg != "" {
				msg += " and "
			}
			msg += fmt.Sprintf(`subfields "%s" conflict because %s`, label(f.n), why)
			if len(msg) > 1000 {
				msg = msg[:1000] + "..."
			}
		}
		x = append(x, u[max(0, len(u)+len(x)-20):]...)
		y = append(y, v[max(0, len(v)+len(y)-20):]...)
	})
	return msg, x, y
}

package validation

import "fmt"

type field struct{ n, parent, typ *node }

func (c *context) fields(set, parent *node, seen map[string]bool) []field {
	var out []field
	var walk func(*node, *node)
	walk = func(s, p *node) {
		if s == nil {
			return
		}
		for _, spread := range []bool{false, true} {
			for _, f := range s.Children {
				if (f.Kind == "FragmentSpread") != spread {
					continue
				}
				if !c.charge() {
					return
				}
				if f.Kind == "Field" {
					out = append(out, field{f, p, find(p, "fields", name(f)).Child("type")})
					continue
				}
				if f.Kind == "FragmentSpread" {
					if seen[name(f)] {
						continue
					}
					seen[name(f)] = true
					f = c.fragments[name(f)]
					if f == nil {
						continue
					}
				}
				typ := p
				if cond := f.Child("typeCondition"); cond != nil {
					typ = c.schema.Lookup(name(cond))
				}
				walk(f.Child("selectionSet"), typ)
			}
		}
	}
	walk(set, parent)
	return out
}
func (c *context) conflicts(set, parent *node) {
	groups := map[string][]field{}
	var keys []string
	for _, f := range c.fields(set, parent, map[string]bool{}) {
		k := label(f.n)
		if len(groups[k]) == 0 {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], f)
	}
	for _, k := range keys {
		for i, a := range groups[k] {
			for _, b := range groups[k][i+1:] {
				if !c.charge() {
					return
				}
				if c.compared[[2]*node{a.n, b.n}] || c.compared[[2]*node{b.n, a.n}] {
					continue
				}
				c.compared[[2]*node{a.n, b.n}] = true
				why, x, y := c.compare(a, b, false, 0)
				if why != "" {
					c.report("OverlappingFieldsCanBeMerged", fmt.Sprintf(`Fields "%s" conflict because %s. Use different aliases on the fields to fetch both if this was intentional.`, k, why), append(x, y...)...)
				}
			}
		}
	}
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
		for _, arg := range args {
			if printNode(arg.Child("value")) != printNode(find(b.n, "arguments", name(arg)).Child("value")) {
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
	seen := map[string]bool{}
	left := c.fields(a.n.Child("selectionSet"), c.schema.Lookup(name(a.typ)), seen)
	right := c.fields(b.n.Child("selectionSet"), c.schema.Lookup(name(b.typ)), seen)
	msg := ""
	for _, f := range left {
		for _, g := range right {
			if !c.charge() {
				return "", nil, nil
			}
			if label(f.n) != label(g.n) {
				continue
			}
			why, u, v := c.compare(f, g, exclusive, depth+1)
			if why != "" {
				if msg != "" {
					msg += " and "
				}
				msg += fmt.Sprintf(`subfields "%s" conflict because %s`, label(f.n), why)
				x = append(x, u...)
				y = append(y, v...)
			}
		}
	}
	return msg, x, y
}

package validation

import (
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/types"
	"strings"
)

func spreads(d *node) []*node {
	var result []*node
	stack := []*node{d.Child("selectionSet")}
	for len(stack) > 0 {
		set := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if set == nil {
			continue
		}
		for _, child := range set.Children {
			if child.Kind == "FragmentSpread" {
				result = append(result, child)
			} else if sub := child.Child("selectionSet"); sub != nil {
				stack = append(stack, sub)
			}
		}
	}
	return result
}
func (c *context) cycles(d *node, active map[string]int, path []*node) {
	k := name(d)
	if c.visited[k] || !c.charge() {
		return
	}
	c.visited[k] = true
	active[k] = len(path)
	for _, f := range spreads(d) {
		if pos, yes := active[name(f)]; yes {
			via := ""
			if pos < len(path) {
				var labels []string
				for _, p := range path[pos:] {
					labels = append(labels, name(p))
				}
				via = " via " + strings.Join(labels, ", ")
			}
			c.report("NoFragmentCycles", fmt.Sprintf(`Cannot spread fragment "%s" within itself%s.`, name(f), via), append(path[pos:], f)...)
		} else if frag := c.fragments[name(f)]; frag != nil {
			c.cycles(frag, active, append(path, f))
		}
	}
	delete(active, k)
}
func (c *context) variables(d *node) {
	stack := []*node{d}
	seen := map[string]bool{}
	var uses []usage
	for len(stack) > 0 && c.charge() {
		x := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		uses = append(uses, c.uses[x]...)
		for _, f := range spreads(x) {
			if !seen[name(f)] {
				seen[name(f)] = true
				c.used[name(f)] = true
				if frag := c.fragments[name(f)]; frag != nil {
					stack = append(stack, frag)
				}
			}
		}
	}
	defined := map[string]*node{}
	used := map[string]bool{}
	vars := members(d, "variableDefinitions")
	for _, v := range vars {
		defined[name(v.Child("variable"))] = v
	}
	by, in := "", ""
	if name(d) != "" {
		by = fmt.Sprintf(` by operation "%s"`, name(d))
		in = fmt.Sprintf(` in operation "%s"`, name(d))
	}
	for _, u := range uses {
		k := name(u.variable)
		used[k] = true
		if defined[k] == nil {
			c.report("NoUndefinedVariables", fmt.Sprintf(`Variable "$%s" is not defined%s.`, k, by), u.variable, d)
		}
	}
	for _, v := range vars {
		k := name(v.Child("variable"))
		if !used[k] {
			c.report("NoUnusedVariables", fmt.Sprintf(`Variable "$%s" is never used%s.`, k, in), v)
		}
	}
	for _, u := range uses {
		k := name(u.variable)
		v := defined[k]
		if v == nil || u.expected == nil {
			continue
		}
		t := v.Child("type")
		if c.schema.Lookup(name(t)) == nil {
			continue
		}
		expected := u.expected
		def := v.Child("defaultValue")
		if expected.Kind == "NonNullType" && t.Kind != "NonNullType" && (u.hasDefault || def != nil && def.Kind != "NullValue") {
			expected = expected.Child("type")
		}
		if !types.SafeChange(expected, t, false) {
			c.report("VariablesInAllowedPosition", fmt.Sprintf(`Variable "$%s" of type "%s" used in position expecting type "%s".`, k, printNode(t), printNode(u.expected)), v, u.variable)
		}
	}
}
func (c *context) subscription(d, root *node) {
	seen := map[string]bool{}
	var keys []string
	fields := map[string][]*node{}
	var forbidden []*node
	var walk func(*node)
	walk = func(set *node) {
		if set == nil {
			return
		}
		for _, f := range set.Children {
			if !c.charge() {
				return
			}
			for _, dir := range members(f, "directives") {
				if name(dir) == "skip" || name(dir) == "include" {
					forbidden = append(forbidden, dir)
				}
			}
			if f.Kind == "Field" {
				k := label(f)
				if len(fields[k]) == 0 {
					keys = append(keys, k)
				}
				fields[k] = append(fields[k], f)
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
			cond := f.Child("typeCondition")
			if cond == nil || c.overlap(root, c.schema.Lookup(name(cond))) {
				walk(f.Child("selectionSet"))
			}
		}
	}
	walk(d.Child("selectionSet"))
	prefix := "Anonymous Subscription"
	if name(d) != "" {
		prefix = fmt.Sprintf(`Subscription "%s"`, name(d))
	}
	if len(forbidden) > 0 {
		c.report("SingleFieldSubscription", prefix+" must not use `@skip` or `@include` directives in the top level selection.", forbidden...)
		return
	}
	if len(keys) > 1 {
		var extra []*node
		for _, k := range keys[1:] {
			extra = append(extra, fields[k]...)
		}
		c.report("SingleFieldSubscription", prefix+" must select only one top level field.", extra...)
	}
	for _, k := range keys {
		if strings.HasPrefix(name(fields[k][0]), "__") {
			c.report("SingleFieldSubscription", prefix+" must not select an introspection top level field.", fields[k]...)
		}
	}
}

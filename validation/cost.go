package validation

import (
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/types"
	"math"
)

type metrics struct {
	nested, cost int
	cycle        bool
}

// Measure nested selections separately from the work contributed by each spread.
func (c *context) measure(n *node, memo map[*node]metrics, level int, parent string) metrics {
	if n == nil {
		return metrics{}
	}
	if m, ok := memo[n]; ok {
		return m
	}
	if level > 96 || !c.charge() {
		return metrics{cycle: true, cost: math.MaxInt}
	}
	memo[n] = metrics{cycle: true}
	var result metrics
	for _, f := range n.Children {
		if !c.charge() {
			break
		}
		target := f
		if f.Kind == "FragmentSpread" {
			target = c.fragments[name(f)]
		}
		sub := target.Child("selectionSet")
		next := parent
		if f.Kind == "Field" {
			next = name(find(c.schema.Lookup(parent), "fields", name(f)).Child("type"))
		} else if cond := target.Child("typeCondition"); cond != nil {
			next = name(cond)
		}
		m := c.measure(sub, memo, level+1, next)
		if f.Kind == "Field" {
			if sub != nil {
				m.nested++
			}
			if m.cost < math.MaxInt {
				if c.opt.FieldCost != nil {
					m.cost = c.opt.FieldCost(parent, f, m.cost)
					if m.cost < 0 {
						m.cost = math.MaxInt
					}
				} else {
					m.cost++
				}
			}
			if name(f) == "__schema" || c.excluded(f) {
				m.cost = 0
			}
		}
		result.nested = max(result.nested, m.nested)
		result.cost += min(math.MaxInt-result.cost, m.cost)
		result.cycle = result.cycle || m.cycle
	}
	memo[n] = result
	return result
}
func (c *context) excluded(n *node) bool {
	for _, d := range members(n, "directives") {
		v := find(d, "arguments", "if").Child("value")
		if v == nil {
			continue
		}
		b := v.Value == "true"
		if v.Kind == "Variable" {
			var ok bool
			b, ok = c.opt.Variables[name(v)]
			if !ok {
				continue
			}
		}
		if name(d) == "include" && !b || name(d) == "skip" && b {
			return true
		}
	}
	return false
}
func (c *context) limits(d *node, complexity bool) {
	if !complexity && c.opt.Depth <= 0 {
		return
	}
	m := c.measure(d.Child("selectionSet"), map[*node]metrics{}, 0, c.schema.Roots[d.Value])
	depth := max(0, m.nested-1)
	if limit := c.opt.Depth; !complexity && limit > 0 && (depth > limit || m.cycle) {
		c.report("QueryDepth", fmt.Sprintf("Max query depth should be %d but got %d.", limit, max(depth, limit+1)))
	}
	if limit := c.opt.Complexity; complexity && limit > 0 && m.cost > limit {
		c.report("QueryComplexity", fmt.Sprintf("Max query complexity should be %d but got %d.", limit, m.cost))
	}
}

// OperationCost measures a validated operation with the effective argument values.
func OperationCost(schema *types.Schema, op *node, fragments map[string]*node, opt Options) int {
	c := context{schema: schema, fragments: fragments, opt: opt, budget: 32768}
	if opt.Remaining != nil {
		c.budget = *opt.Remaining
		defer func() { *opt.Remaining = max(c.budget, 0) }()
	}
	m := c.measure(op.Child("selectionSet"), map[*node]metrics{}, 0, schema.Roots[op.Value])
	if len(c.errors) > 0 || m.cycle {
		return math.MaxInt
	}
	return m.cost
}

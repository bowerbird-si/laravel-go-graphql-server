package language

import "fmt"

// Track the maximum depth for each directed spread edge. Memoizing a finished
// fragment keeps validation independent of the number of paths reaching it.
type path struct {
	name  string
	depth int
}

type definition struct {
	depth int
	first *Token
	edges []path
}

func checkSpreads(doc *Node, limit int) *SyntaxError {
	defs := map[string]*definition{}
	order := []string{}
	for _, n := range doc.Children {
		key := ""
		if n.Kind == "FragmentDefinition" {
			key = n.Child("name").Value
		} else if n.Kind != "OperationDefinition" {
			continue
		}
		def := defs[key]
		if def == nil {
			def = &definition{}
			defs[key] = def
			order = append(order, key)
		}
		var collect func(*Node, int)
		collect = func(item *Node, d int) {
			switch item.Kind {
			case "SelectionSet", "ObjectValue", "ListValue", "StringValue", "BooleanValue", "EnumValue", "IntValue", "FloatValue", "NullValue", "Variable":
				d++
			case "FragmentSpread":
				if def.first == nil {
					def.first = item.Loc
				}
				def.edges = append(def.edges, path{item.Child("name").Value, d})
			}
			if key != "" {
				def.depth = max(def.depth, d)
			}
			for _, c := range item.Children {
				collect(c, d)
			}
		}
		collect(n.Child("selectionSet"), 0)
	}
	fail := func(t *Token) *SyntaxError {
		return &SyntaxError{fmt.Sprintf("Syntax Error: Recursion depth limit of %d exceeded", limit), t.Start, t.Line, t.Column}
	}
	var cycle *Token
	done := map[string]int{}
	active := map[string]bool{}
	type frame struct {
		name         string
		index, depth int
	}
	for _, root := range order {
		if _, ok := done[root]; ok {
			continue
		}
		stack := []frame{{root, 0, defs[root].depth}}
		active[root] = true
		for len(stack) > 0 {
			f := &stack[len(stack)-1]
			def := defs[f.name]
			if f.index == len(def.edges) {
				done[f.name] = f.depth
				delete(active, f.name)
				stack = stack[:len(stack)-1]
				continue
			}
			e := def.edges[f.index]
			target := defs[e.name]
			depth, ok := done[e.name]
			if !ok && target != nil {
				if !active[e.name] {
					active[e.name] = true
					stack = append(stack, frame{e.name, 0, target.depth})
					continue
				}
				if cycle == nil {
					cycle = def.first
				}
				depth = target.depth
			}
			if e.depth+depth > limit {
				return fail(def.first)
			}
			f.depth = max(f.depth, e.depth+depth)
			f.index++
		}
	}
	if cycle != nil {
		maxDepth, total := 0, 0
		for _, def := range defs {
			maxDepth = max(maxDepth, def.depth)
			m := 0
			for _, e := range def.edges {
				m = max(m, e.depth)
			}
			total += m
		}
		if total+maxDepth > limit {
			return fail(cycle)
		}
	}
	return nil
}

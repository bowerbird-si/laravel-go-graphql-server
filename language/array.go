package language

import "fmt"

// FromArray reconstructs the named properties of a PHP AST array.
func FromArray(obj map[string]any) (*Node, error) {
	var build func(map[string]any, string, int) (*Node, error)
	build = func(o map[string]any, role string, depth int) (*Node, error) {
		kind, _ := o["kind"].(string)
		if kind == "" || depth > 128 {
			return nil, fmt.Errorf("invalid AST node")
		}
		n := &Node{Kind: kind, Role: role}
		n.Block, _ = o["block"].(bool)
		n.Repeatable, _ = o["repeatable"].(bool)
		for _, key := range []string{"operation", "description", "alias", "name", "variableDefinitions", "variable", "typeCondition", "type", "interfaces", "arguments", "defaultValue", "directives", "selectionSet", "selections", "value", "values", "fields", "definitions", "operationTypes", "types", "locations"} {
			value := o[key]
			if value == nil {
				continue
			}
			list, ok := value.([]any)
			if !ok {
				list = []any{value}
			}
			for _, item := range list {
				if child, ok := item.(map[string]any); ok {
					c, err := build(child, key, depth+1)
					if err != nil {
						return nil, err
					}
					n.Children = append(n.Children, c)
				} else if key == "value" || key == "operation" {
					n.Value = fmt.Sprint(item)
				}
			}
		}
		return n, nil
	}
	return build(obj, "", 0)
}

// VisitInParallel walks once while each visitor can independently skip or stop.
func VisitInParallel(root *Node, visitors ...func(*Node, bool) Action) *Node {
	skipped := make([]*Node, len(visitors))
	done := make([]bool, len(visitors))
	return Visit(root, func(n *Node, leave bool) (*Node, Action) {
		for i, visit := range visitors {
			if done[i] {
				continue
			}
			if skipped[i] != nil {
				if leave && skipped[i] == n {
					skipped[i] = nil
				}
				continue
			}
			switch visit(n, leave) {
			case Stop:
				done[i] = true
			case Skip:
				if !leave {
					skipped[i] = n
				}
			case Remove:
				for j, x := range skipped {
					if x == n {
						skipped[j] = nil
					}
				}
				return nil, Remove
			}
		}
		return n, Continue
	})
}

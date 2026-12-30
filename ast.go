package graphqlserver

import (
	"encoding/json"
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/language"
	"strings"
)

// TypeFromAST resolves the named definition inside a list or non-null reference.
func (s *Schema) TypeFromAST(t *node) *node { return s.schema.Lookup(name(t)) }

// ValueFromAST applies the schema's input coercion to a literal.
func (s *Schema) ValueFromAST(t, v *node, vars Object) (result any, err error) {
	defer func() {
		if cause := recover(); cause != nil {
			err = fmt.Errorf("%v", cause)
		}
	}()
	if t == nil || v == nil || s.TypeFromAST(t) == nil {
		return nil, fmt.Errorf("unknown type or missing value")
	}
	e := execution{s: s, vars: vars, remaining: s.opt.ExecutionBudget}
	return e.literal(t, v, 0), nil
}

// ASTFromValue converts an input value to GraphQL syntax, including enum tokens.
func (s *Schema) ASTFromValue(t *node, value any) (*node, error) {
	var render func(*node, any, int) (string, error)
	render = func(t *node, v any, depth int) (string, error) {
		if depth > 48 || t == nil {
			return "", fmt.Errorf("invalid input type")
		}
		if t.Kind == "NonNullType" {
			if v == nil {
				return "", fmt.Errorf("expected non-null value")
			}
			t = t.Child("type")
		}
		if v == nil {
			return "null", nil
		}
		var parts []string
		if t.Kind == "ListType" {
			list, ok := v.([]any)
			if !ok {
				list = []any{v}
			}
			for _, it := range list {
				item, err := render(t.Child("type"), it, depth+1)
				if err != nil {
					return "", err
				}
				parts = append(parts, item)
			}
			return "[" + strings.Join(parts, ", ") + "]", nil
		}
		d := s.TypeFromAST(t)
		if d == nil {
			return "", fmt.Errorf("unknown type %s", name(t))
		}
		switch d.Value {
		case "enum":
			if str, ok := v.(string); ok && find(d, "values", str) != nil {
				return str, nil
			}
			return "", fmt.Errorf("invalid enum value")
		case "input":
			obj, ok := v.(Object)
			if !ok {
				return "", fmt.Errorf("expected input object")
			}
			for _, f := range members(d, "fields") {
				if item, ok := obj[name(f)]; ok {
					lit, err := render(f.Child("type"), item, depth+1)
					if err != nil {
						return "", err
					}
					parts = append(parts, name(f)+": "+lit)
				}
			}
			return "{" + strings.Join(parts, ", ") + "}", nil
		}
		if serialize := s.schema.Scalars[name(t)].Serialize; serialize != nil {
			var err error
			v, err = serialize(normalize(name(t), v))
			if err != nil {
				return "", err
			}
		}
		b, err := json.Marshal(v)
		return string(b), err
	}
	text, err := render(t, value, 0)
	if err != nil {
		return nil, err
	}
	n, bad := language.ParseValue(text, language.Options{})
	if bad != nil {
		return nil, fmt.Errorf("%s", bad.Message)
	}
	return n, nil
}

// TypeInfo describes the current visitor scope.
type TypeInfo struct{ Parent, Type, Field, InputType, Directive, Argument *language.Node }

// VisitWithTypeInfo tracks output fields, arguments and input types during a walk.
func (s *Schema) VisitWithTypeInfo(root *node, visit func(*language.Node, bool, TypeInfo) language.Action) *node {
	stack := []TypeInfo{{}}
	return language.Visit(root, func(n *node, leave bool) (*node, language.Action) {
		info := stack[len(stack)-1]
		if !leave {
			switch n.Kind {
			case "OperationDefinition":
				info.Type = s.schema.Lookup(s.schema.Roots[n.Value])
			case "FragmentDefinition", "InlineFragment":
				if t := n.Child("typeCondition"); t != nil {
					info.Type = s.TypeFromAST(t)
				}
			case "SelectionSet":
				info.Parent = info.Type
			case "Field":
				info.Field = find(info.Parent, "fields", name(n))
				info.Type = s.TypeFromAST(info.Field.Child("type"))
			case "Directive":
				info.Directive = s.schema.Directive(name(n))
			case "Argument":
				def := info.Field
				if info.Directive != nil {
					def = info.Directive
				}
				info.Argument = find(def, "arguments", name(n))
				info.InputType = info.Argument.Child("type")
			case "VariableDefinition":
				info.InputType = n.Child("type")
			case "ObjectField":
				info.InputType = find(s.TypeFromAST(info.InputType), "fields", name(n)).Child("type")
			case "ListValue":
				if info.InputType != nil && info.InputType.Kind == "NonNullType" {
					info.InputType = info.InputType.Child("type")
				}
				if info.InputType != nil && info.InputType.Kind == "ListType" {
					info.InputType = info.InputType.Child("type")
				}
			}
			stack = append(stack, info)
		}
		action := visit(n, leave, info)
		if leave || action != language.Continue {
			stack = stack[:len(stack)-1]
		}
		return n, action
	})
}

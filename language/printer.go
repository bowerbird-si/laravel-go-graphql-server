package language

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// PrintBlockString encodes a dedented block string, preserving significant whitespace.
func PrintBlockString(value string, minimize bool) string {
	text := strings.ReplaceAll(value, `"""`, `\"""`)
	lines := strings.Split(text, "\n")
	single := len(lines) == 1
	leading := !single
	for _, s := range lines[1:] {
		if s != "" && s[0] != ' ' && s[0] != '\t' {
			leading = false
		}
	}
	triple := strings.HasSuffix(text, `\"""`)
	trailing := strings.HasSuffix(text, `"`) && !triple || strings.HasSuffix(text, `\`)
	multi := !minimize && (!single || utf8.RuneCountInString(value) > 70 || trailing || triple)
	if leading || multi && !(single && strings.HasPrefix(text, " ") || single && strings.HasPrefix(text, "\t")) {
		text = "\n" + text
	}
	if multi || trailing {
		text += "\n"
	}
	return `"""` + text + `"""`
}

// StripIgnoredCharacters drops comments and unnecessary whitespace without changing string escapes.
func StripIgnoredCharacters(source string) (string, *SyntaxError) {
	ts, err := Lex(source, 0)
	if err != nil {
		return "", err
	}
	chars := []rune(source)
	var b strings.Builder
	last := false
	for _, t := range ts {
		if t.Kind == "<EOF>" || t.Kind == "Comment" {
			continue
		}
		word := len(t.Kind) > 1 && t.Kind != "..."
		if last && (word || t.Kind == "...") {
			b.WriteByte(' ')
		}
		if t.Kind == "BlockString" {
			b.WriteString(PrintBlockString(t.Value, true))
		} else {
			b.WriteString(string(chars[t.Start:t.End]))
		}
		last = word
	}
	return b.String(), nil
}
func wrap(before, text, after string) string {
	if text == "" {
		return ""
	}
	return before + text + after
}
func block(s string) string { return wrap("{\n  ", strings.ReplaceAll(s, "\n", "\n  "), "\n}") }
func words(parts ...string) string {
	out := parts[:0]
	for _, s := range parts {
		if s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, " ")
}

// Print formats an AST using the PHP printer's layout.
func Print(n *Node) string {
	if n == nil {
		return ""
	}
	parts := map[string][]string{}
	for _, c := range n.Children {
		parts[c.Role] = append(parts[c.Role], Print(c))
	}
	get := func(role string) string { return strings.Join(parts[role], "") }
	join := func(role, sep string) string { return strings.Join(parts[role], sep) }
	name := get("name")
	typ := get("type")
	ds := join("directives", " ")
	ss := get("selectionSet")
	desc := wrap("", get("description"), "\n")
	args := wrap("(", join("arguments", ", "), ")")
	vars := wrap("(", join("variableDefinitions", ", "), ")")
	prefix := wrap("", get("alias"), ": ") + name
	if n.Kind == "Field" && len(prefix)+len(args) > 80 || (n.Kind == "FieldDefinition" || n.Kind == "DirectiveDefinition") && strings.Contains(args, "\n") {
		args = wrap("(\n  ", strings.ReplaceAll(join("arguments", "\n"), "\n", "\n  "), "\n)")
	}
	switch n.Kind {
	case "Document":
		return join("definitions", "\n\n") + "\n"
	case "OperationDefinition":
		if n.Value == "query" && name+vars+ds == "" {
			return ss
		}
		return words(n.Value, name+vars, ds, ss)
	case "FragmentDefinition":
		return words("fragment", name+vars, "on", get("typeCondition"), ds, ss)
	case "FragmentSpread":
		return words("..."+name, ds)
	case "InlineFragment":
		return words("...", wrap("on ", get("typeCondition"), ""), ds, ss)
	case "SelectionSet":
		return block(join("selections", "\n"))
	case "Field":
		return words(prefix+args, ds, ss)
	case "Directive":
		return "@" + name + args
	case "Argument", "ObjectField":
		return name + ": " + get("value")
	case "Variable":
		return "$" + name
	case "VariableDefinition", "InputValueDefinition":
		return desc + words(get("variable")+name+": "+typ, wrap("= ", get("defaultValue"), ""), ds)
	case "StringValue":
		if n.Block {
			return PrintBlockString(n.Value, false)
		}
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(n.Value)
		return strings.TrimSuffix(b.String(), "\n")
	case "IntValue", "FloatValue", "BooleanValue", "NullValue", "EnumValue", "Name":
		return n.Value
	case "ObjectValue":
		return "{ " + join("fields", ", ") + " }"
	case "ListValue":
		return "[" + join("values", ", ") + "]"
	case "NamedType":
		return name
	case "ListType":
		return "[" + typ + "]"
	case "NonNullType":
		return typ + "!"
	case "DirectiveDefinition":
		repeat := ""
		if n.Repeatable {
			repeat = " repeatable"
		}
		return desc + "directive @" + name + args + repeat + " on " + join("locations", " | ")
	case "FieldDefinition":
		return desc + words(name+args+": "+typ, ds)
	case "EnumValueDefinition":
		return desc + words(name, ds)
	case "OperationTypeDefinition":
		return n.Value + ": " + typ
	}
	keyword := n.Value
	if strings.HasSuffix(n.Kind, "Extension") {
		keyword = "extend " + keyword
	}
	return desc + words(keyword, name, wrap("implements ", join("interfaces", " & "), ""), ds, wrap("= ", join("types", " | "), ""), block(join("fields", "\n")+join("values", "\n")+join("operationTypes", "\n")))
}

// Action controls traversal after entering a node.
type Action uint8

const (
	// Continue visits children in source order.
	Continue Action = iota
	// Skip leaves this subtree untouched.
	Skip
	// Stop ends traversal.
	Stop
	// Remove deletes the current node.
	Remove
)

// Visit walks the tree in place. The callback may replace a node by returning
// another one. Returning nil keeps the original node unless the action is Remove.
func Visit(root *Node, fn func(*Node, bool) (*Node, Action)) *Node {
	stopped := false
	var walk func(*Node, int) *Node
	walk = func(n *Node, depth int) *Node {
		if n == nil || stopped || depth > 256 {
			return n
		}
		role := n.Role
		for _, leave := range []bool{false, true} {
			replacement, action := fn(n, leave)
			if replacement != nil {
				n = replacement
				n.Role = role
			}
			switch action {
			case Remove:
				return nil
			case Stop:
				stopped = true
				return n
			case Skip:
				return n
			}
			if !leave {
				children := n.Children[:0]
				for _, c := range n.Children {
					if child := walk(c, depth+1); child != nil {
						children = append(children, child)
					}
				}
				n.Children = children
				if stopped {
					return n
				}
			}
		}
		return n
	}
	return walk(root, 0)
}

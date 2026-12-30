package language

import (
	"fmt"
	"strings"
)

// Options configures the PHP parser extensions. Hard request limits remain active.
type Options struct {
	NoLocation, AllowLegacySDLEmptyFields, AllowLegacySDLImplementsInterfaces, ExperimentalFragmentVariables bool
	RecursionLimit, MaxTokens                                                                                int
}

// Node stores each child under its grammar role, preserving source order.
type Node struct {
	Kind, Value, Role string
	Block, Repeatable bool
	Loc               *Token
	Children          []*Node
}

// Child finds the first child of a named role.
func (n *Node) Child(role string) *Node {
	if n != nil {
		for _, c := range n.Children {
			if c.Role == role {
				return c
			}
		}
	}
	return nil
}
func (n *Node) add(role string, child *Node) {
	if child != nil {
		child.Role = role
		n.Children = append(n.Children, child)
	}
}

type parser struct {
	options     Options
	tokens      []Token
	i, depth    int
	err, lexErr *SyntaxError
}

func (p *parser) cur() Token {
	if p.i < len(p.tokens) {
		return p.tokens[p.i]
	}
	if p.err == nil {
		p.err = p.lexErr
	}
	return Token{Kind: "<EOF>"}
}
func (p *parser) at(k string) bool {
	t := p.cur()
	return t.Kind == k || t.Kind == "Name" && k[0] >= 'a' && t.Value == k
}
func (p *parser) skip(k string) bool {
	if p.err == nil && p.at(k) && p.err == nil {
		p.i++
		return true
	}
	return false
}
func (p *parser) fail(t Token, msg string) {
	if p.err == nil {
		p.err = &SyntaxError{"Syntax Error: " + msg, t.Start, t.Line, t.Column}
	}
}
func description(t Token) string {
	switch t.Kind {
	case "Name", "String", "BlockString", "Int", "Float":
		return t.Kind + ` "` + t.Value + `"`
	}
	return t.Kind
}
func (p *parser) unexpected() { t := p.cur(); p.fail(t, "Unexpected "+description(t)) }
func (p *parser) need(k string) Token {
	t := p.cur()
	if !p.skip(k) {
		if k == "on" {
			k = `"on"`
		}
		p.fail(t, "Expected "+k+", found "+description(t))
	}
	return t
}
func (p *parser) node(k string) *Node {
	t := p.cur()
	n := &Node{Kind: k}
	if !p.options.NoLocation {
		n.Loc = &t
	}
	return n
}
func (p *parser) finish(n *Node) *Node {
	if n.Loc != nil && p.i > 0 && p.i <= len(p.tokens) {
		n.Loc.End = p.tokens[p.i-1].End
	}
	return n
}
func (p *parser) nested() bool {
	if p.err != nil {
		return false
	}
	if p.depth >= p.options.RecursionLimit {
		p.fail(p.cur(), fmt.Sprintf("Recursion depth limit of %d exceeded", p.depth))
		return false
	}
	p.depth++
	return true
}
func (p *parser) name() *Node  { n := p.node("Name"); n.Value = p.need("Name").Value; return n }
func (p *parser) named() *Node { n := p.node("NamedType"); n.add("name", p.name()); return p.finish(n) }
func (p *parser) variable() *Node {
	n := p.node("Variable")
	p.need("$")
	n.add("name", p.name())
	return p.finish(n)
}
func (p *parser) typ() *Node {
	if !p.nested() {
		return nil
	}
	defer func() { p.depth-- }()
	outer := p.node("NonNullType")
	n := p.node("ListType")
	if p.skip("[") {
		n.add("type", p.typ())
		p.need("]")
		p.finish(n)
	} else {
		n = p.named()
	}
	if p.skip("!") {
		outer.add("type", n)
		return p.finish(outer)
	}
	return n
}
func (p *parser) value(constant bool) *Node {
	if !p.nested() {
		return nil
	}
	defer func() { p.depth-- }()
	t := p.cur()
	n := p.node(t.Kind + "Value")
	switch t.Kind {
	case "$":
		if !constant {
			return p.variable()
		}
		p.unexpected()
	case "[":
		p.i++
		n.Kind = "ListValue"
		for p.err == nil && !p.skip("]") {
			n.add("values", p.value(constant))
		}
	case "{":
		p.i++
		n.Kind = "ObjectValue"
		for p.err == nil && !p.skip("}") {
			n.add("fields", p.pair("ObjectField", constant))
		}
	case "Int", "Float", "Name", "BlockString", "String":
		p.i++
		n.Value = t.Value
		switch t.Kind {
		case "Name":
			n.Kind = "EnumValue"
			if t.Value == "null" {
				n.Kind = "NullValue"
			} else if t.Value == "true" || t.Value == "false" {
				n.Kind = "BooleanValue"
			}
		case "BlockString":
			n.Kind = "StringValue"
			n.Block = true
		}
	default:
		p.unexpected()
	}
	return p.finish(n)
}
func (p *parser) pair(kind string, constant bool) *Node {
	n := p.node(kind)
	n.add("name", p.name())
	p.need(":")
	n.add("value", p.value(constant))
	return p.finish(n)
}
func (p *parser) args(n *Node, constant bool) {
	if p.skip("(") {
		for p.err == nil {
			n.add("arguments", p.pair("Argument", constant))
			if p.skip(")") {
				break
			}
		}
	}
}
func (p *parser) directives(n *Node, constant bool) {
	for p.err == nil && p.at("@") {
		d := p.node("Directive")
		p.i++
		d.add("name", p.name())
		p.args(d, constant)
		n.add("directives", p.finish(d))
	}
}
func (p *parser) variables(n *Node) {
	if p.skip("(") {
		for p.err == nil {
			v := p.node("VariableDefinition")
			v.add("variable", p.variable())
			p.need(":")
			v.add("type", p.typ())
			if p.skip("=") {
				v.add("defaultValue", p.value(true))
			}
			p.directives(v, true)
			n.add("variableDefinitions", p.finish(v))
			if p.skip(")") {
				break
			}
		}
	}
}
func (p *parser) selection() *Node {
	if !p.nested() {
		return nil
	}
	defer func() { p.depth-- }()
	n := p.node("SelectionSet")
	p.need("{")
	for p.err == nil {
		f := p.node("Field")
		if p.skip("...") {
			f.Kind = "InlineFragment"
			if p.skip("on") {
				f.add("typeCondition", p.named())
			} else if p.at("Name") {
				f.Kind = "FragmentSpread"
				f.add("name", p.name())
			}
		} else {
			a := p.name()
			if p.skip(":") {
				f.add("alias", a)
				a = p.name()
			}
			f.add("name", a)
			p.args(f, false)
		}
		p.directives(f, false)
		if f.Kind == "InlineFragment" || f.Kind == "Field" && p.at("{") {
			f.add("selectionSet", p.selection())
		}
		n.add("selections", p.finish(f))
		if p.skip("}") {
			break
		}
	}
	return p.finish(n)
}
func (p *parser) definition() *Node {
	n := p.node("OperationDefinition")
	switch {
	case p.at("{"):
		n.Value = "query"
	case p.at("query") || p.at("mutation") || p.at("subscription"):
		n.Value = p.need("Name").Value
		if p.at("Name") {
			n.add("name", p.name())
		}
		p.variables(n)
		p.directives(n, false)
	case p.skip("fragment"):
		n.Kind = "FragmentDefinition"
		if p.at("on") {
			p.unexpected()
		}
		n.add("name", p.name())
		if p.options.ExperimentalFragmentVariables {
			p.variables(n)
		}
		p.need("on")
		n.add("typeCondition", p.named())
		p.directives(n, false)
	default:
		return p.schema()
	}
	n.add("selectionSet", p.selection())
	return p.finish(n)
}
func (p *parser) desc(n *Node) {
	if p.at("String") || p.at("BlockString") {
		n.add("description", p.value(true))
	}
}
func (p *parser) input() *Node {
	n := p.node("InputValueDefinition")
	p.desc(n)
	n.add("name", p.name())
	p.need(":")
	n.add("type", p.typ())
	if p.skip("=") {
		n.add("defaultValue", p.value(true))
	}
	p.directives(n, true)
	return p.finish(n)
}
func (p *parser) argDefs(n *Node) {
	if p.skip("(") {
		for p.err == nil {
			n.add("arguments", p.input())
			if p.skip(")") {
				break
			}
		}
	}
}

const locations = " QUERY MUTATION SUBSCRIPTION FIELD FRAGMENT_DEFINITION FRAGMENT_SPREAD INLINE_FRAGMENT VARIABLE_DEFINITION SCHEMA SCALAR OBJECT FIELD_DEFINITION ARGUMENT_DEFINITION INTERFACE UNION ENUM ENUM_VALUE INPUT_OBJECT INPUT_FIELD_DEFINITION "

var typeKinds = map[string]string{"schema": "Schema", "scalar": "ScalarType", "type": "ObjectType", "interface": "InterfaceType", "input": "InputObjectType", "union": "UnionType", "enum": "EnumType", "directive": "Directive"}

func (p *parser) schema() *Node {
	n := p.node("")
	ext := p.skip("extend")
	if !ext {
		p.desc(n)
	}
	t := p.cur()
	k := t.Value
	kind := typeKinds[k]
	if t.Kind != "Name" || kind == "" || ext && k == "directive" {
		p.unexpected()
		return n
	}
	p.i++
	n.Kind = kind + "Definition"
	if ext {
		n.Kind = kind + "Extension"
	}
	n.Value = k
	if k == "directive" {
		p.need("@")
	}
	if k != "schema" {
		n.add("name", p.name())
	}
	if k == "directive" {
		p.argDefs(n)
		n.Repeatable = p.skip("repeatable")
		p.need("on")
		p.skip("|")
		for p.err == nil {
			loc := p.cur()
			if loc.Kind == "Name" && !strings.Contains(locations, " "+loc.Value+" ") {
				p.unexpected()
			}
			n.add("locations", p.name())
			if !p.skip("|") {
				break
			}
		}
		return p.finish(n)
	}
	before := len(n.Children)
	if (k == "type" || k == "interface") && p.skip("implements") {
		p.skip("&")
		for p.err == nil {
			n.add("interfaces", p.named())
			if !p.skip("&") && !(p.options.AllowLegacySDLImplementsInterfaces && p.at("Name")) {
				break
			}
		}
	}
	p.directives(n, true)
	switch k {
	case "union":
		if p.skip("=") {
			p.skip("|")
			for p.err == nil {
				n.add("types", p.named())
				if !p.skip("|") {
					break
				}
			}
		}
	case "schema", "input", "enum", "interface", "type":
		if k == "schema" && !ext || p.at("{") {
			p.need("{")
			if !(p.options.AllowLegacySDLEmptyFields && (k == "type" || k == "interface") && p.skip("}")) {
				for p.err == nil {
					switch k {
					case "schema":
						m := p.node("OperationTypeDefinition")
						if p.at("Name") && !p.at("query") && !p.at("mutation") && !p.at("subscription") {
							p.unexpected()
						}
						m.Value = p.need("Name").Value
						p.need(":")
						m.add("type", p.named())
						n.add("operationTypes", p.finish(m))
					case "input":
						n.add("fields", p.input())
					default:
						f := p.node("FieldDefinition")
						p.desc(f)
						f.add("name", p.name())
						role := "fields"
						if k == "enum" {
							role = "values"
							f.Kind = "EnumValueDefinition"
						} else {
							p.argDefs(f)
							p.need(":")
							f.add("type", p.typ())
						}
						p.directives(f, true)
						n.add(role, p.finish(f))
					}
					if p.skip("}") {
						break
					}
				}
			}
		}
	}
	if ext && len(n.Children) == before {
		p.unexpected()
	}
	return p.finish(n)
}
func parse(source string, opt Options, mode string) (*Node, *SyntaxError) {
	if opt.RecursionLimit <= 0 || opt.RecursionLimit > 48 {
		opt.RecursionLimit = 48
	}
	tokens, err := scan(source, opt.MaxTokens, mode == "schema")
	p := parser{options: opt, lexErr: err}
	p.options.NoLocation = false
	for _, t := range tokens {
		if t.Kind != "Comment" {
			p.tokens = append(p.tokens, t)
		}
	}
	var n *Node
	switch mode {
	case "type":
		n = p.typ()
	case "value":
		n = p.value(false)
	default:
		n = p.node("Document")
		for p.err == nil {
			n.add("definitions", p.definition())
			if p.at("<EOF>") {
				break
			}
		}
		if n.Loc != nil {
			n.Loc.Start = 0
			n.Loc.Line = 0
			n.Loc.Column = 0
			n.Loc.End = p.cur().End
		}
	}
	p.need("<EOF>")
	if p.err != nil {
		return nil, p.err
	}
	if mode == "document" {
		if err := checkSpreads(n, opt.RecursionLimit); err != nil {
			return nil, err
		}
	}
	if opt.NoLocation {
		Visit(n, func(c *Node, _ bool) (*Node, Action) { c.Loc = nil; return nil, Continue })
	}
	return n, nil
}

// Parse reads an executable or schema document.
func Parse(source string, opt Options) (*Node, *SyntaxError) { return parse(source, opt, "document") }

// ParseType reads a type reference.
func ParseType(source string, opt Options) (*Node, *SyntaxError) { return parse(source, opt, "type") }

// ParseValue reads a variable or literal.
func ParseValue(source string, opt Options) (*Node, *SyntaxError) { return parse(source, opt, "value") }

// ParseSchema accepts application SDL without request size limits.
func ParseSchema(source string) (*Node, *SyntaxError) { return parse(source, Options{}, "schema") }

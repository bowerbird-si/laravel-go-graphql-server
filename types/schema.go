package types

import (
	"fmt"
	"strings"
	"sync"

	"github.com/bowerbird-si/laravel-go-graphql-server/language"
)

// Schema indexes named definitions without expanding references between types.
// Order is the declaration order used by SchemaPrinter.
type Schema struct {
	source            string
	Definitions       []*language.Node
	Types, Directives map[string]*language.Node
	Roots             map[string]string
	Scalars           map[string]Scalar
	SchemaNode        *language.Node
}

// Lazy defers a named definition until the schema is materialized.
type Lazy func() (*language.Node, error)

// Once ensures a field or type factory is evaluated once.
func Once(factory Lazy) Lazy { return sync.OnceValues(factory) }

// Name returns the name of a definition or its innermost named type.
func Name(n *language.Node) string {
	for n != nil {
		if n.Kind == "Name" {
			return n.Value
		}
		if a := n.Child("name"); a != nil {
			return a.Value
		}
		n = n.Child("type")
	}
	return ""
}

// Members selects the named role in source order.
func Members(n *language.Node, role string) []*language.Node {
	var result []*language.Node
	if n != nil {
		for _, c := range n.Children {
			if c.Role == role {
				result = append(result, c)
			}
		}
	}
	return result
}

// Find selects a named child, for example an argument or directive.
func Find(n *language.Node, role, name string) *language.Node {
	if n != nil {
		for _, c := range n.Children {
			if c.Role == role && Name(c) == name {
				return c
			}
		}
	}
	return nil
}

// BuildSchema parses SDL and validates the resulting type graph.
func BuildSchema(sdl string) (*Schema, error) {
	doc, err := language.Parse(sdl, language.Options{})
	if err != nil {
		return nil, err
	}
	return build(sdl, doc.Children)
}

// Extend returns a new schema. Existing definitions are not changed.
func (s *Schema) Extend(sdl string) (*Schema, error) {
	doc, err := language.Parse(sdl, language.Options{})
	if err != nil {
		return nil, err
	}
	defs := append([]*language.Node{}, s.Definitions...)
	next, e := Build(append(defs, doc.Children...))
	if e == nil {
		for k, v := range s.Scalars {
			next.Scalars[k] = v
		}
	}
	return next, e
}

// Build combines parsed definitions and lazy application types.
func Build(definitions []*language.Node, lazy ...Lazy) (*Schema, error) {
	return build("", definitions, lazy...)
}
func build(source string, definitions []*language.Node, lazy ...Lazy) (*Schema, error) {
	s := &Schema{source: source, Types: map[string]*language.Node{}, Directives: map[string]*language.Node{}, Roots: map[string]string{}, Scalars: map[string]Scalar{}}
	for name := range scalarErrors {
		s.Scalars[name], _ = Builtin(name)
		s.Types[name] = &language.Node{Kind: "ScalarTypeDefinition", Value: "scalar", Children: []*language.Node{{Kind: "Name", Value: name, Role: "name"}}}
	}
	defs := append([]*language.Node{}, definitions...)
	for _, load := range lazy {
		n, err := load()
		if err != nil {
			return nil, err
		}
		defs = append(defs, n)
	}
	var extensions []*language.Node
	declared := map[string]bool{}
	for _, node := range defs {
		if node == nil {
			return nil, diagnostic("expected a schema definition")
		}
		if strings.HasSuffix(node.Kind, "Extension") {
			extensions = append(extensions, node)
			continue
		}
		clone := *node
		clone.Children = append([]*language.Node{}, node.Children...)
		n := &clone
		name := Name(n)
		switch n.Kind {
		case "SchemaDefinition":
			if s.SchemaNode != nil {
				msg := "Must provide only one schema definition."
				for _, a := range Members(s.SchemaNode, "operationTypes") {
					for _, b := range Members(n, "operationTypes") {
						if a.Value == b.Value {
							msg += "\n\nThere can be only one " + a.Value + " type in schema."
						}
					}
				}
				return nil, diagnostic("%s", msg)
			}
			s.SchemaNode = n
		case "DirectiveDefinition":
			if s.Directives[name] != nil {
				return nil, diagnostic(`There can be only one directive named "@%s".`, name)
			}
			s.Directives[name] = n
		case "ScalarTypeDefinition", "EnumTypeDefinition", "ObjectTypeDefinition", "InterfaceTypeDefinition", "UnionTypeDefinition", "InputObjectTypeDefinition":
			if declared[name] {
				return nil, diagnostic(`There can be only one type named "%s".`, name)
			}
			declared[name] = true
			s.Types[name] = n
		default:
			return nil, diagnostic("Cannot build a schema from %s.", n.Kind)
		}
		s.Definitions = append(s.Definitions, n)
	}
	if s.SchemaNode == nil {
		for _, root := range []string{"Query", "Mutation", "Subscription"} {
			if s.Types[root] != nil {
				s.Roots[strings.ToLower(root)] = root
			}
		}
	}
	for _, ext := range extensions {
		name := Name(ext)
		base := s.Types[name]
		if ext.Kind == "SchemaExtension" {
			if s.SchemaNode == nil {
				s.SchemaNode = &language.Node{Kind: "SchemaDefinition", Value: "schema"}
				s.Definitions = append(s.Definitions, s.SchemaNode)
			}
			base = s.SchemaNode
		}
		if base == nil {
			return nil, diagnostic(`Cannot extend type "%s" because it is not defined.`, name)
		}
		if base.Value != ext.Value {
			return nil, diagnostic(`Cannot extend non-%s type "%s".`, ext.Value, name)
		}
		for _, c := range ext.Children {
			if c.Role != "name" {
				base.Children = append(base.Children, c)
			}
		}
	}
	for _, root := range Members(s.SchemaNode, "operationTypes") {
		if s.Roots[root.Value] != "" {
			return nil, diagnostic("There can be only one %s type in schema.", root.Value)
		}
		s.Roots[root.Value] = Name(root)
	}
	if err := s.AssertValid(); err != nil {
		return nil, err
	}
	return s, nil
}

// PossibleTypes returns concrete members of an interface or union.
func (s *Schema) PossibleTypes(name string) []string {
	n := s.Types[name]
	var out []string
	if n == nil {
		return nil
	}
	if n.Value == "union" {
		for _, t := range Members(n, "types") {
			out = append(out, Name(t))
		}
	} else {
		for _, t := range s.Definitions {
			if t.Value == "type" && Find(t, "interfaces", name) != nil {
				out = append(out, Name(t))
			}
		}
	}
	return out
}

func (s *Schema) checkDirectives(n *language.Node) error {
	for _, d := range Members(n, "directives") {
		name := Name(d)
		def := s.Directives[name]
		if def == nil {
			switch name {
			case "deprecated", "specifiedBy", "oneOf", "include", "skip":
				continue
			}
			return diagnostic(`Unknown directive "@%s".`, name)
		}
		for _, a := range Members(d, "arguments") {
			if Find(def, "arguments", Name(a)) == nil {
				return diagnostic(`Unknown argument "%s" on directive "@%s".`, Name(a), name)
			}
		}
		for _, a := range Members(def, "arguments") {
			if required(a) && Find(d, "arguments", Name(a)) == nil {
				return diagnostic(`Directive "@%s" argument "%s" of type "%s" is required but not provided.`, name, Name(a), language.Print(a.Child("type")))
			}
		}
	}
	return nil
}

func required(a *language.Node) bool {
	return a.Child("type") != nil && a.Child("type").Kind == "NonNullType" && a.Child("defaultValue") == nil
}
func (s *Schema) reference(t *language.Node, input bool, path string) error {
	def := s.Types[Name(t)]
	if def == nil {
		return diagnostic(`Unknown type "%s".`, Name(t))
	}
	if input && def.Value != "scalar" && def.Value != "enum" && def.Value != "input" {
		return s.locate(diagnostic("The type of %s must be Input Type but got: %s.", path, language.Print(t)), t)
	}
	if !input && def.Value == "input" {
		return s.locate(diagnostic("The type of %s must be Output Type but got: %s.", path, language.Print(t)), t)
	}
	return nil
}
func (s *Schema) arguments(n *language.Node, path string) error {
	seen := map[string]bool{}
	for _, a := range Members(n, "arguments") {
		key := path + "(" + Name(a) + ":)"
		if seen[key] {
			return diagnostic(`Argument "%s" can only be defined once.`, key)
		}
		seen[key] = true
		if err := s.reference(a.Child("type"), true, key); err != nil {
			return err
		}
		if err := s.checkDirectives(a); err != nil {
			return err
		}
	}
	return nil
}

// AssertValid checks operation types, field types, arguments and abstract types.
func (s *Schema) AssertValid() error {
	if s.Roots["query"] == "" {
		return diagnostic("Query root type must be provided.")
	}
	for _, op := range []string{"query", "mutation", "subscription"} {
		if name := s.Roots[op]; name != "" {
			if t := s.Types[name]; t == nil {
				return diagnostic(`Unknown type "%s".`, name)
			} else if t.Value != "type" {
				return diagnostic("%s root type must be Object type, it cannot be %s.", strings.ToUpper(op[:1])+op[1:], name)
			}
		}
	}
	for _, n := range s.Definitions {
		name := Name(n)
		if err := s.checkDirectives(n); err != nil {
			return err
		}
		if n.Value == "directive" {
			if err := s.arguments(n, "@"+name); err != nil {
				return err
			}
		}
		if (n.Value == "type" || n.Value == "interface") && n.Child("fields") == nil {
			return diagnostic("Type %s must define one or more fields.", name)
		}
		if n.Value == "input" && n.Child("fields") == nil {
			return diagnostic("Input Object type %s must define one or more fields.", name)
		}
		if n.Value == "enum" && n.Child("values") == nil {
			return diagnostic("Enum type %s must define one or more values.", name)
		}
		if n.Value == "union" && n.Child("types") == nil {
			return diagnostic("Union type %s must define one or more member types.", name)
		}
		seen := map[string]bool{}
		for _, field := range Members(n, "fields") {
			key := name + "." + Name(field)
			if seen[key] {
				return diagnostic(`Field "%s" can only be defined once.`, key)
			}
			seen[key] = true
			if err := s.checkDirectives(field); err != nil {
				return err
			}
			if err := s.reference(field.Child("type"), n.Value == "input", key); err != nil {
				return err
			}
			if err := s.arguments(field, key); err != nil {
				return err
			}
			if Find(n, "directives", "oneOf") != nil {
				if field.Child("type").Kind == "NonNullType" {
					return diagnostic("OneOf input object type %s field %s must be nullable.", name, Name(field))
				}
				if field.Child("defaultValue") != nil {
					return diagnostic("OneOf input object type %s field %s cannot have a default value.", name, Name(field))
				}
			}
		}
		for _, v := range Members(n, "values") {
			if seen[Name(v)] {
				return diagnostic(`Enum value "%s.%s" can only be defined once.`, name, Name(v))
			}
			seen[Name(v)] = true
		}
		union := map[string]bool{}
		for _, m := range Members(n, "types") {
			if union[Name(m)] {
				return diagnostic("Union type %s can only include type %s once.", name, Name(m))
			}
			union[Name(m)] = true
			if t := s.Types[Name(m)]; t == nil || t.Value != "type" {
				return s.locate(diagnostic("Union type %s can only include Object types, it cannot include %s.", name, Name(m)), m)
			}
		}
		for _, i := range Members(n, "interfaces") {
			iface := s.Types[Name(i)]
			if iface == nil || iface.Value != "interface" {
				return diagnostic("Type %s must only implement Interface types, it cannot implement %s.", name, Name(i))
			}
			if err := s.contract(n, iface); err != nil {
				return err
			}
		}
	}
	return s.inputCycles()
}

func (s *Schema) locate(err error, nodes ...*language.Node) error {
	if s.source == "" {
		return err
	}
	source := language.NewSource(s.source, "")
	msg := err.Error()
	for _, node := range nodes {
		t := node.Loc
		if t == nil {
			continue
		}
		msg += fmt.Sprintf("\n\nGraphQL request (%d:%d)\n", t.Line, t.Column)
		for i := max(1, t.Line-1); i <= t.Line+1; i++ {
			if line, ok := source.Line(i); ok {
				prefix := fmt.Sprintf("%d: ", i)
				msg += prefix + line + "\n"
				if i == t.Line {
					msg += strings.Repeat(" ", len(prefix)+t.Column-1) + "^\n"
				}
			}
		}
		msg = strings.TrimSuffix(msg, "\n")
	}
	return diagnostic("%s\n", msg)
}

// Diagnostic preserves the wording and punctuation of a PHP schema exception.
type Diagnostic string

func (e Diagnostic) Error() string { return string(e) }

func diagnostic(format string, args ...any) error {
	return Diagnostic(fmt.Sprintf(format, args...))
}

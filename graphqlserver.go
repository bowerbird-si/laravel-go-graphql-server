// Port of webonyx/graphql-php 15.54.6 and rebing/graphql-laravel 10.3.0 (MIT).
package graphqlserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/bowerbird-si/laravel-go-graphql-server/language"
	"github.com/bowerbird-si/laravel-go-graphql-server/types"
	"github.com/bowerbird-si/laravel-go-graphql-server/validation"
)

type node = language.Node

var name = types.Name
var find = types.Find
var members = types.Members

// Object holds named fields or arguments, for example Object{"id":"42"}.
type Object = map[string]any

// Request holds StandardServer parameters. Supply Query for a single operation.
type Request struct {
	http, readOnly bool
	Query          string
	QueryID        string
	OperationName  string
	Variables      Object
	Extensions     Object
	Root           Object `json:"-"`
}

// Field carries ResolveInfo, including coerced arguments and immediate selections.
type Field struct {
	Parent     Object
	Type, Name string
	Arguments  Object
	Selection  []*node
	Variables  Object
}

// Resolver computes one field. Ordinary errors stay private.
type Resolver func(context.Context, Field) (any, error)

// ClientError exposes an intentional message and GraphQL extensions.
type ClientError struct {
	Message    string
	Extensions Object
}

func (e ClientError) Error() string { return e.Message }

// Options sets schema policy. Zero values retain the default budgets.
type Options struct {
	Depth, Complexity           int
	DisableIntrospection, Debug bool
	Resolvers                   map[string]Resolver
	Scalars                     map[string]func(any) (any, error)
	// Literals maps scalar names to checks. A nonempty string is a public rejection reason.
	Literals    map[string]func(*language.Node) string
	ScalarTypes map[string]types.Scalar
	Rules       []validation.Rule
	Middleware  []func(Resolver) Resolver
}

// Schema is an executable schema. Freeze its options before serving requests.
type Schema struct {
	schema *types.Schema
	opt    Options
}

// New implements BuildSchema::build. Use New("type Query { ok: Boolean }", Options{}).
func New(sdl string, opt Options) (*Schema, error) {
	schema, err := types.BuildSchema(sdl)
	if err != nil {
		return nil, err
	}
	return FromSchema(schema, opt), nil
}

// FromSchema attaches execution options to a validated schema.
func FromSchema(source *types.Schema, opt Options) *Schema {
	schema := *source
	schema.Scalars = map[string]types.Scalar{}
	for k, v := range source.Scalars {
		schema.Scalars[k] = v
	}
	for k, v := range opt.ScalarTypes {
		schema.Scalars[k] = v
	}
	for k, check := range opt.Literals {
		scalar := schema.Scalars[k]
		scalar.ParseLiteral = func(n *node) (any, error) {
			if why := check(n); why != "" {
				return nil, errors.New(why)
			}
			return raw(n, nil), nil
		}
		schema.Scalars[k] = scalar
	}
	if opt.Depth <= 0 || opt.Depth > 32 {
		opt.Depth = 13
	}
	if opt.Complexity <= 0 || opt.Complexity > 1000 {
		opt.Complexity = 500
	}
	return &Schema{&schema, opt}
}

// Introspection returns a schema copy with the requested introspection policy.
func (s *Schema) Introspection(enabled bool) *Schema {
	clone := *s
	clone.opt.DisableIntrospection = !enabled
	return &clone
}

// SDL prints the schema as GraphQL type definitions.
func (s *Schema) SDL() string {
	return s.schema.Print(types.PrintOptions{})
}

// Definition describes a code-first object type, such as Definition{"Query", []string{"ok: Boolean!"}}.
type Definition struct {
	Name   string
	Fields []string
}

// Build combines code-first object definitions with optional supporting SDL.
func Build(options Options, sdl string, types ...Definition) (*Schema, error) {
	var b strings.Builder
	b.WriteString(sdl)
	for _, t := range types {
		fmt.Fprintf(&b, "\ntype %s {\n%s\n}", t.Name, strings.Join(t.Fields, "\n"))
	}
	return New(b.String(), options)
}

func failure(msg string) Object { return Object{"errors": []Object{{"message": msg}}} }

const limit = "Request limit exceeded."
const internal = "Internal server error"

func location(n *node) []validation.Location {
	if n == nil || n.Loc == nil {
		return nil
	}
	return []validation.Location{{Line: n.Loc.Line, Column: n.Loc.Column}}
}

func parse(text string) (*node, Object) {
	if len(text) > 65536 {
		return nil, failure(limit)
	}
	doc, err := language.Parse(text, language.Options{RecursionLimit: 48, MaxTokens: 4096})
	if err != nil {
		return nil, Object{"errors": []Object{{"message": err.Message, "locations": []validation.Location{{Line: err.Line, Column: err.Column}}}}}
	}
	return doc, nil
}

func (s *Schema) check(doc *node, frags map[string]*node) Object {
	fields, aliases, spreads, work := 0, 0, 0, 0
	active := map[string]bool{}
	var walk func(*node, int, int) bool
	walk = func(n *node, depth, h int) bool {
		if n == nil {
			return true
		}
		if h > 48 {
			return false
		}
		counts := map[string]int{}
		for _, f := range n.Children {
			work++
			if work > 4096 || len(name(f)) > 256 {
				return false
			}
			switch f.Kind {
			case "Field":
				fields++
				if f.Child("alias") != nil {
					aliases++
				}
				k := label(f)
				work += counts[k]
				counts[k]++
				if fields > 1000 || aliases > 100 || work > 4096 || depth > s.opt.Depth || len(k) > 256 || !walk(f.Child("selectionSet"), depth+1, h+1) {
					return false
				}
			case "InlineFragment":
				if !walk(f.Child("selectionSet"), depth, h+1) {
					return false
				}
			case "FragmentSpread":
				spreads++
				if spreads > 128 {
					return false
				}
				k := name(f)
				if !active[k] {
					active[k] = true
					if !walk(frags[k].Child("selectionSet"), depth, h+1) {
						return false
					}
					delete(active, k)
				}
			}
		}
		return true
	}
	for _, d := range doc.Children {
		if d.Kind == "OperationDefinition" && !walk(d.Child("selectionSet"), 1, 0) {
			return failure(limit)
		}
	}
	return nil
}

// Execute implements GraphQL::executeQuery and returns the decoded JSON envelope.
func (s *Schema) Execute(ctx context.Context, r Request) Object { return s.execute(ctx, r, nil) }
func (s *Schema) execute(ctx context.Context, r Request, order map[string][]string) (result Object) {
	defer func() {
		if recover() != nil {
			result = failure(internal)
		}
	}()
	if b, err := json.Marshal(r.Variables); err != nil || len(b) > 65536 {
		return failure(limit)
	}
	doc, bad := parse(r.Query)
	if bad != nil {
		return bad
	}
	frags := map[string]*node{}
	var op *node
	ops := 0
	for _, d := range doc.Children {
		switch d.Kind {
		case "FragmentDefinition":
			frags[name(d)] = d
		case "OperationDefinition":
			ops++
			if r.OperationName == "" || name(d) == r.OperationName {
				op = d
			}
		}
	}
	if r.http {
		count := 0
		for _, d := range doc.Children {
			if d.Kind == "OperationDefinition" && (r.OperationName == "" || name(d) == r.OperationName) {
				count++
			}
		}
		if count != 1 {
			return failure("Failed to determine operation type")
		}
		if r.readOnly && op.Value != "query" {
			return failure("GET supports only query operation")
		}
	}
	if bad = s.check(doc, frags); bad != nil {
		return bad
	}
	flags := map[string]bool{}
	for k, v := range r.Variables {
		if b, ok := v.(bool); ok {
			flags[k] = b
		}
	}
	errs := validation.Validate(s.schema, doc, validation.Options{Variables: flags, Complexity: s.opt.Complexity, DisableIntrospection: s.opt.DisableIntrospection, Custom: s.opt.Rules})
	if len(errs) > 0 {
		items := []Object{}
		for _, err := range errs {
			item := Object{"message": err.Message}
			if len(err.Locations) > 0 {
				item["locations"] = err.Locations
			}
			items = append(items, item)
		}
		return Object{"errors": items}
	}
	if r.OperationName == "" && ops > 1 {
		return failure("Must provide operation name if query contains multiple operations.")
	}
	if op == nil {
		if r.OperationName != "" {
			return failure(fmt.Sprintf("Unknown operation named %q.", r.OperationName))
		}
		return failure("Must provide an operation.")
	}
	root := s.schema.Roots[op.Value]
	if root == "" {
		return Object{"errors": []Object{{"message": "Schema is not configured for " + op.Value + "s.", "locations": location(op)}}}
	}
	ex := execution{ctx: ctx, s: s, vars: Object{}, remaining: 10000, frags: frags, order: order, mutation: op.Value == "mutation"}
	ex.variables(op, r.Variables)
	if len(ex.errors) > 0 {
		return Object{"errors": ex.errors}
	}
	data, failed := ex.object(root, r.Root, op.Child("selectionSet").Children, nil)
	result = Object{}
	if !failed {
		result["data"] = data
	}
	if len(ex.errors) > 0 {
		result["errors"] = ex.errors
	}
	return result
}

// Port of webonyx/graphql-php 15.54.6 and rebing/graphql-laravel 10.3.0 (MIT).
package graphqlserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/formatter"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/lexer"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/vektah/gqlparser/v2/validator"
	"github.com/vektah/gqlparser/v2/validator/core"
	"github.com/vektah/gqlparser/v2/validator/rules"
)

// Object holds named fields or arguments, for example Object{"id":"42"}.
type Object = map[string]any

// Request holds StandardServer parameters. Supply Query for a single operation.
type Request struct {
	Query         string
	QueryID       string
	OperationName string
	Variables     Object
	Extensions    Object
	Root          Object `json:"-"`
}

// Field carries ResolveInfo, including coerced arguments and immediate selections.
type Field struct {
	Parent     Object
	Type, Name string
	Arguments  Object
	Selection  ast.SelectionSet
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
	Literals   map[string]func(*ast.Value) string
	Middleware []func(Resolver) Resolver
}

// Schema is an executable schema. Freeze its options before serving requests.
type Schema struct {
	schema *ast.Schema
	opt    Options
}

// New implements BuildSchema::build. Use New("type Query { ok: Boolean }", Options{}).
func New(sdl string, opt Options) (*Schema, error) {
	doc, err := parser.ParseSchemas(validator.Prelude, &ast.Source{Input: sdl})
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, def := range doc.Definitions {
		known[def.Name] = true
	}
	for _, ext := range doc.Extensions {
		if !known[ext.Name] {
			return nil, gqlerror.ErrorPosf(ext.Position, "Cannot extend type %q because it is not defined.", ext.Name)
		}
	}
	schema, err := validator.ValidateSchemaDocument(doc)
	if err != nil {
		return nil, err
	}
	if opt.Depth <= 0 || opt.Depth > 32 {
		opt.Depth = 13
	}
	if opt.Complexity <= 0 || opt.Complexity > 1000 {
		opt.Complexity = 500
	}
	return &Schema{schema, opt}, nil
}

// Introspection returns a schema copy with the requested introspection policy.
func (s *Schema) Introspection(enabled bool) *Schema {
	clone := *s
	clone.opt.DisableIntrospection = !enabled
	return &clone
}

// SDL prints the schema as GraphQL type definitions.
func (s *Schema) SDL() string {
	var b bytes.Buffer
	formatter.NewFormatter(&b).FormatSchema(s.schema)
	return b.String()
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

func syntax(err error) Object {
	if e, ok := err.(*gqlerror.Error); ok {
		msg := strings.Replace(e.Message, "expected at least one definition, found", "Expected Name, found", 1)
		if strings.HasPrefix(msg, "Invalid number,") {
			msg = strings.TrimSuffix(msg, ".")
		}
		return Object{"errors": []Object{{"message": "Syntax Error: " + msg, "locations": e.Locations}}}
	}
	return failure("Syntax Error: Invalid document.")
}

func parse(text string) (*ast.QueryDocument, Object) {
	if len(text) > 65536 {
		return nil, failure(limit)
	}
	src := &ast.Source{Input: text}
	l := lexer.New(src)
	depth := 0
	for i := 0; ; i++ {
		if i > 4096 {
			return nil, failure(limit)
		}
		tok, err := l.ReadToken()
		if err != nil {
			return nil, syntax(err)
		}
		if tok.Kind == lexer.EOF {
			break
		}
		switch tok.Kind {
		case lexer.BraceL, lexer.ParenL, lexer.BracketL:
			depth++
		case lexer.BraceR, lexer.ParenR, lexer.BracketR:
			depth--
		}
		if depth > 48 || tok.Kind == lexer.Name && len(tok.Value) > 256 {
			return nil, failure(limit)
		}
	}
	doc, err := parser.ParseQueryWithTokenLimit(src, 4096)
	if err != nil {
		idx := indexSource(src)
		switch idx.at(0).Value {
		case "type", "input", "enum", "scalar", "interface", "union":
			if idx.at(1).Kind == lexer.Name {
				return nil, Object{"errors": []Object{{"message": fmt.Sprintf("The %q definition is not executable.", idx.at(1).Value), "locations": []gqlerror.Location{idx.loc(0)}}}}
			}
		}
	}
	if err != nil {
		return nil, syntax(err)
	}
	return doc, nil
}

func location(pos *ast.Position) []Object { return []Object{{"line": pos.Line, "column": pos.Column}} }

func (s *Schema) check(doc *ast.QueryDocument) Object {
	fragments := map[string]ast.SelectionSet{}
	for _, f := range doc.Fragments {
		fragments[f.Name] = f.SelectionSet
	}
	aliases, fields, spreads, work := 0, 0, 0, 0
	active := map[string]bool{}
	repetitions := map[string]int{}
	var walk func(ast.SelectionSet, int, int) Object
	walk = func(set ast.SelectionSet, d, h int) Object {
		if h > 48 {
			return failure(limit)
		}
		for _, item := range set {
			work++
			if work > 4096 {
				return failure(limit)
			}
			var err Object
			switch f := item.(type) {
			case *ast.Field:
				fields++
				work += repetitions[f.Alias]
				repetitions[f.Alias]++
				if work > 4096 {
					return failure(limit)
				}
				if f.Alias != f.Name {
					aliases++
				}
				if aliases > 100 || fields > 1000 {
					return failure(limit)
				}
				if d > s.opt.Depth {
					return failure(fmt.Sprintf("Max query depth should be %d but got %d.", s.opt.Depth, d))
				}
				if s.opt.DisableIntrospection && (f.Name == "__type" || f.Name == "__schema") {
					return Object{"errors": []Object{{"message": "GraphQL introspection is not allowed, but the query contained __schema or __type", "locations": location(f.Position)}}}
				}
				err = walk(f.SelectionSet, d+1, h+1)
			case *ast.InlineFragment:
				err = walk(f.SelectionSet, d, h+1)
			case *ast.FragmentSpread:
				spreads++
				if spreads > 128 {
					return failure(limit)
				}
				if active[f.Name] {
					idx := indexSource(f.Position.Src)
					i := idx.starts[gqlerror.Location{Line: f.Position.Line, Column: f.Position.Column}]
					return Object{"errors": []Object{{"message": fmt.Sprintf("Cannot spread fragment %q within itself.", f.Name), "locations": []gqlerror.Location{idx.loc(i - 1)}}}}
				}
				active[f.Name] = true
				err = walk(fragments[f.Name], d, h+1)
				delete(active, f.Name)
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	for _, o := range doc.Operations {
		before := fields
		if err := walk(o.SelectionSet, 1, 0); err != nil {
			return err
		}
		if fields-before > s.opt.Complexity {
			return failure(fmt.Sprintf("Max query complexity should be %d but got %d.", s.opt.Complexity, fields-before))
		}
	}
	for _, f := range doc.Fragments {
		if err := walk(f.SelectionSet, 1, 0); err != nil {
			return err
		}
	}
	return nil
}

// Execute implements GraphQL::executeQuery and returns the decoded JSON envelope.
func (s *Schema) Execute(ctx context.Context, r Request) (result Object) {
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
	if bad = s.check(doc); bad != nil {
		return bad
	}
	if s.schema.Subscription != nil {
		if err := subscriptionDirectives(doc); err != nil {
			return err
		}
	}
	checks := rules.NewDefaultRules()
	if len(s.opt.Literals) > 0 {
		checks.AddRule("ScalarLiterals", func(events *core.Events, add core.AddErrFunc) {
			events.OnValue(func(_ *core.Walker, v *ast.Value) {
				if v.ExpectedType == nil || v.Kind == ast.NullValue || v.Kind == ast.Variable {
					return
				}
				name := v.ExpectedType.Name()
				if check := s.opt.Literals[name]; check != nil {
					if why := check(v); why != "" {
						add(core.Message("Expected value of type %q, found %s; %s", name, v.String(), why), core.At(v.Position))
					}
				}
			})
		})
	}
	overlap := rules.NewOverlappingFieldsCanBeMergedRule(rules.OverlappingFieldsCanBeMergedLimits{MaxComparisons: 8192, MaxConflicts: 100})
	checks.ReplaceRule(overlap.Name, overlap.RuleFunc)
	if errs := validator.ValidateWithRules(s.schema, doc, checks); len(errs) > 0 {
		return validationErrors(doc, errs)
	}
	var op *ast.OperationDefinition
	if r.OperationName == "" {
		if len(doc.Operations) > 1 {
			return failure("Must provide operation name if query contains multiple operations.")
		}
		if len(doc.Operations) == 0 {
			return failure("Must provide an operation.")
		}
		op = doc.Operations[0]
	} else {
		op = doc.Operations.ForName(r.OperationName)
		if op == nil {
			return failure(fmt.Sprintf("Unknown operation named %q.", r.OperationName))
		}
	}
	root := s.schema.Query
	switch op.Operation {
	case ast.Mutation:
		root = s.schema.Mutation
	case ast.Subscription:
		root = s.schema.Subscription
	}
	if root == nil {
		return failure("Schema is not configured for " + string(op.Operation) + "s.")
	}
	vars, err := validator.VariableValues(s.schema, op, r.Variables)
	if err != nil {
		return failure(err.Error())
	}
	ex := execution{ctx: ctx, s: s, vars: vars, remaining: 10000}
	data, failed := ex.object(root.Name, r.Root, op.SelectionSet, nil)
	result = Object{}
	if !failed {
		result["data"] = data
	}
	if len(ex.errors) > 0 {
		result["errors"] = ex.errors
	}
	return result
}

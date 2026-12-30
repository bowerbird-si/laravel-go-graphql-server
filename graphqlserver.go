// Port of webonyx/graphql-php 15.54.6 and rebing/graphql-laravel 10.3.0 (MIT).
package graphqlserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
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

// batchBudget holds the allowances that the entries of one batch share.
type batchBudget struct{ work, meta, complexity, validation int }

// Request holds StandardServer parameters. Supply Query for a single operation.
type Request struct {
	batch          *batchBudget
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
	Plan       QueryPlan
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
	ExecutionBudget, IntrospectionBudget int
	Policies                             map[string][]Policy
	ResolveType                          map[string]func(context.Context, Object) string
	IsTypeOf                             map[string]func(context.Context, Object) bool
	Visible                              func(object, field string) bool
	TypeLoader                           func(string) (string, error)
	LoadTypes                            []string
	FieldComplexity                      map[string]func(int, Object) int
	Report                               func(context.Context, []any, error)
	ErrorFormatter                       func(Object) Object
	ErrorsHandler                        func([]Object) []Object
	RejectUnusedVariables                bool
	Depth, Complexity                    int
	DisableIntrospection, Debug          bool
	Resolvers                            map[string]Resolver
	Scalars                              map[string]func(any) (any, error)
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
	for _, key := range opt.LoadTypes {
		if opt.TypeLoader == nil {
			return nil, errors.New("missing type loader")
		}
		extra, err := opt.TypeLoader(key)
		if err != nil {
			return nil, err
		}
		sdl += "\n" + extra
	}
	schema, err := types.BuildSchema(sdl)
	if err != nil {
		return nil, err
	}
	return FromSchema(schema, opt)
}

// FromSchema attaches execution options to a validated schema.
func FromSchema(source *types.Schema, opt Options) (*Schema, error) {
	if opt.Visible != nil {
		doc, bad := language.ParseSchema(source.Print(types.PrintOptions{}))
		if bad != nil {
			return nil, errors.New(bad.Message)
		}
		for _, d := range doc.Children {
			if d.Value == "type" || d.Value == "interface" {
				d.Children = slices.DeleteFunc(d.Children, func(f *node) bool { return f.Role == "fields" && !opt.Visible(name(d), name(f)) })
			}
		}
		built, err := types.Build(doc.Children)
		if err != nil {
			return nil, err
		}
		built.Scalars = source.Scalars
		source = built
	}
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
	if opt.Depth < 0 || opt.Depth > 32 || opt.Complexity < 0 || opt.Complexity > 1000 || opt.ExecutionBudget < 0 || opt.IntrospectionBudget < 0 {
		return nil, errors.New("expected depth 1..32, complexity 1..1000 and a positive execution budget (zero selects defaults)")
	}
	if opt.Depth == 0 {
		opt.Depth = 13
	}
	if opt.Complexity == 0 {
		opt.Complexity = 500
	}
	if opt.IntrospectionBudget == 0 {
		opt.IntrospectionBudget = 2000000
	}
	if opt.ExecutionBudget == 0 {
		opt.ExecutionBudget = 1000000
	}
	if opt.Report == nil {
		opt.Report = func(ctx context.Context, path []any, err error) {
			slog.ErrorContext(ctx, "graphql.resolve", "path", path, "error", err)
		}
	}
	check := func(key string) error {
		typ, field, _ := strings.Cut(key, ".")
		d := schema.Lookup(typ)
		if d == nil || (d.Value != "type" && d.Value != "interface") || find(d, "fields", field) == nil {
			return fmt.Errorf("unknown GraphQL field %q", key)
		}
		return nil
	}
	for key, fn := range opt.Resolvers {
		if err := check(key); err != nil {
			return nil, err
		}
		typ, _, _ := strings.Cut(key, ".")
		if schema.Lookup(typ).Value != "type" {
			return nil, fmt.Errorf("resolver requires an object field: %s", key)
		}
		if fn == nil {
			return nil, fmt.Errorf("missing resolver for %s", key)
		}
	}
	for key, fn := range opt.FieldComplexity {
		if err := check(key); err != nil {
			return nil, err
		}
		if fn == nil {
			return nil, fmt.Errorf("missing complexity function for %s", key)
		}
	}
	policies := map[string][]Policy{}
	for key, list := range opt.Policies {
		if err := check(key); err != nil {
			return nil, err
		}
		if len(list) == 0 {
			return nil, fmt.Errorf("missing policy for %s", key)
		}
		for _, policy := range list {
			if policy == nil {
				return nil, fmt.Errorf("missing policy for %s", key)
			}
		}
	}
	for _, d := range schema.Definitions {
		if d.Value != "type" {
			continue
		}
		for _, f := range members(d, "fields") {
			key := name(d) + "." + name(f)
			for _, iface := range members(d, "interfaces") {
				policies[key] = append(policies[key], opt.Policies[name(iface)+"."+name(f)]...)
			}
			policies[key] = append(policies[key], opt.Policies[key]...)
		}
	}
	opt.Policies = policies
	return &Schema{&schema, opt}, nil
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
const metaBudgetError = "Introspection budget exceeded (introspection_budget)."

func (r Request) limitError(msg string) Object {
	if r.batch != nil {
		msg += " This limit applies to the whole batch."
	}
	return failure(msg)
}

const budgetError = "Execution budget exceeded (execution_budget)."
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
		if cause := recover(); cause != nil {
			switch v := cause.(type) {
			case argumentError:
				result = Object{"errors": []Object{{"message": v.message, "locations": location(v.at)}}}
			case error:
				s.opt.Report(ctx, nil, v)
				result = failure(internal)
			default:
				if cause == budgetError || cause == metaBudgetError {
					result = r.limitError(fmt.Sprint(cause))
				} else {
					s.opt.Report(ctx, nil, fmt.Errorf("%v", cause))
					result = failure(internal)
				}
			}
		}
	}()
	if b, err := json.Marshal(r.Variables); err != nil || len(b) > 65536 {
		return failure(limit)
	}
	defer func() {
		if items, ok := result["errors"].([]Object); ok {
			if format := s.opt.ErrorFormatter; format != nil {
				for i, item := range items {
					items[i] = format(item)
				}
			}
			if handle := s.opt.ErrorsHandler; handle != nil {
				items = handle(items)
			}
			result["errors"] = items
		}
	}()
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
	if s.opt.RejectUnusedVariables {
		unused := map[string]bool{}
		for k := range r.Variables {
			unused[k] = true
		}
		for _, d := range doc.Children {
			if d.Kind == "OperationDefinition" {
				for _, v := range members(d, "variableDefinitions") {
					delete(unused, name(v.Child("variable")))
				}
			}
		}
		if len(unused) > 0 {
			var keys []string
			for k := range unused {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			return failure("The following variables were provided but not consumed: " + strings.Join(keys, ", "))
		}
	}
	options := validation.Options{DisableIntrospection: s.opt.DisableIntrospection, Custom: s.opt.Rules}
	if r.batch != nil {
		options.Remaining = &r.batch.validation
	}
	errs := validation.Validate(s.schema, doc, options)
	if r.batch != nil && r.batch.validation <= 0 {
		return r.limitError("Validation budget exceeded.")
	}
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
	ex := execution{ctx: ctx, s: s, vars: Object{}, remaining: s.opt.ExecutionBudget, metaRemaining: s.opt.IntrospectionBudget, frags: frags, order: order, mutation: op.Value == "mutation"}
	limitCost := s.opt.Complexity
	if b := r.batch; b != nil {
		ex.remaining, ex.metaRemaining, limitCost = b.work, b.meta, b.complexity
		defer func() { b.work, b.meta = ex.remaining, ex.metaRemaining }()
	}
	ex.variables(op, r.Variables)
	if len(ex.errors) > 0 {
		return Object{"errors": ex.errors}
	}
	flags := map[string]bool{}
	for k, v := range ex.vars {
		if b, ok := v.(bool); ok {
			flags[k] = b
		}
	}
	cost := validation.OperationCost(s.schema, op, frags, validation.Options{Remaining: options.Remaining, Variables: flags, FieldCost: func(parent string, f *node, child int) int {
		fn := s.opt.FieldComplexity[parent+"."+name(f)]
		if fn == nil {
			return child + 1
		}
		args := ex.args(find(s.schema.Lookup(parent), "fields", name(f)), f, "arguments", 0)
		ex.account(args, 0)
		return fn(child, args)
	}})
	if r.batch != nil && r.batch.validation <= 0 {
		return r.limitError("Validation budget exceeded.")
	}
	if cost > limitCost {
		return r.limitError(fmt.Sprintf("Max query complexity should be %d but got %d.", limitCost, cost))
	}
	if r.batch != nil {
		r.batch.complexity -= cost
	}
	var failed bool
	data := ex.object(root, r.Root, op.Child("selectionSet").Children, nil, func() { failed = true })
	ex.flush()
	result = Object{}
	if !failed {
		if len(data) == 0 {
			result["data"] = []any{}
		} else {
			result["data"] = data
		}
	}
	if len(ex.errors) > 0 {
		result["errors"] = ex.errors
	}
	return result
}

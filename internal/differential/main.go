// Command differential reads the shared generator's NDJSON stream.
package main

import (
	"context"
	"encoding/json"
	"errors"
	g "github.com/bowerbird-si/laravel-go-graphql-server"
	"os"
)

func main() {
	d := json.NewDecoder(os.Stdin)
	e := json.NewEncoder(os.Stdout)
	e.SetEscapeHTML(false)
	ctx := context.Background()
	for d.More() {
		var c struct {
			Schema, Query, Intro, Row string
			Limit                     int
			Variables, Root           g.Object
		}
		if err := d.Decode(&c); err != nil {
			panic(err)
		}
		echo := func(_ context.Context, f g.Field) (any, error) { return f.Arguments["filter"].(g.Object)["key"], nil }
		opt := g.Options{Resolvers: map[string]g.Resolver{"Query.echo": echo, "Mutation.echo": echo,
			"Query.delayed": func(context.Context, g.Field) (any, error) {
				return g.Later(func(context.Context) (any, error) { return "later", nil }), nil
			},
			"Query.fail": func(context.Context, g.Field) (any, error) { return nil, errors.New("private") }}}
		if c.Row != "" {
			opt = g.Options{Policies: map[string][]g.Policy{c.Row + ".guarded": {func(_ context.Context, f g.Field) (bool, error) { return f.Parent["allowed"] == true, nil }}}, Resolvers: map[string]g.Resolver{
				c.Row + ".guarded": func(_ context.Context, f g.Field) (any, error) { return f.Parent["value"], nil },
				c.Row + ".deferred": func(_ context.Context, f g.Field) (any, error) {
					return g.Later(func(context.Context) (any, error) { return f.Parent["value"], nil }), nil
				},
				c.Row + ".echo": func(_ context.Context, f g.Field) (any, error) { return f.Arguments["n"], nil },
			}}
		}
		if c.Limit > 0 {
			size := func(a g.Object) int { return int(a["first"].(int64) + a["p"].(g.Object)["first"].(int64)) }
			opt = g.Options{Complexity: c.Limit, FieldComplexity: map[string]func(int, g.Object) int{"Query.list": func(child int, a g.Object) int { return child + size(a) }}, Resolvers: map[string]g.Resolver{"Query.list": func(_ context.Context, f g.Field) (any, error) { return size(f.Arguments), nil }}}
		}
		schema, err := g.New(c.Schema, opt)
		if err != nil {
			panic(err)
		}
		response := schema.ExecuteJSON(ctx, g.Request{Query: c.Query, Variables: c.Variables, Root: c.Root})
		meta := schema.ExecuteJSON(ctx, g.Request{Query: c.Intro})
		if err := e.Encode([]any{response, schema.SDL(), meta}); err != nil {
			panic(err)
		}
	}
}

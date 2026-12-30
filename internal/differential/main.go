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
			Schema, Query, Intro string
			Variables, Root      g.Object
		}
		if err := d.Decode(&c); err != nil {
			panic(err)
		}
		echo := func(_ context.Context, f g.Field) (any, error) { return f.Arguments["filter"].(g.Object)["key"], nil }
		schema, err := g.New(c.Schema, g.Options{Resolvers: map[string]g.Resolver{"Query.echo": echo, "Mutation.echo": echo,
			"Query.delayed": func(context.Context, g.Field) (any, error) {
				return g.Later(func(context.Context) (any, error) { return "later", nil }), nil
			},
			"Query.fail": func(context.Context, g.Field) (any, error) { return nil, errors.New("private") }}})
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

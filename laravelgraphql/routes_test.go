package laravelgraphql

import (
	"context"
	graphql "github.com/bowerbird-si/laravel-go-graphql-server"
	"go.laravel.com/routing"
	"testing"
)

func TestRoutes(t *testing.T) {
	schema, err := graphql.Build(graphql.Options{}, "", graphql.Definition{Name: "Query", Fields: []string{"items: ItemPagination"}}, graphql.Definition{Name: "Item", Fields: []string{"id: ID!"}}, PaginationType("Item"), SimplePaginationType("Item"), CursorPaginationType("Item"))
	if err != nil {
		t.Fatal(err)
	}
	router := routing.New()
	Routes(router, map[string]graphql.Server{"default": {Schema: schema}, "second": {Schema: schema}})
}
func TestGuard(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		run := Guard(func(context.Context, graphql.Field) bool { return allowed }, func(graphql.Object) map[string][]string { return map[string][]string{"name": {"Required"}} })(nil)
		_, err := run(t.Context(), graphql.Field{})
		client, ok := err.(graphql.ClientError)
		if !ok {
			t.Fatal(err)
		}
		if allowed && client.Extensions["category"] != "validation" || !allowed && client.Extensions["category"] != "authorization" {
			t.Fatal(client)
		}
	}
}

func TestColumns(t *testing.T) {
	schema, err := graphql.New("type Query { book:Book } type Book { title:String }", graphql.Options{Resolvers: map[string]graphql.Resolver{
		"Query.book": func(_ context.Context, f graphql.Field) (any, error) {
			cols := Columns(f, "id", map[string]string{"title": "book_title"})
			if len(cols) != 2 || cols[1] != "book_title" {
				t.Fatal(cols)
			}
			return graphql.Object{"title": "Tea"}, nil
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res := schema.Execute(t.Context(), graphql.Request{Query: "{book{...F}} fragment F on Book{a:title b:title}"}); res["errors"] != nil {
		t.Fatal(res)
	}
}

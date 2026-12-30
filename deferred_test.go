package graphqlserver

import (
	"context"
	"slices"
	"testing"
)

func TestDeferred(t *testing.T) {
	calls := 0
	s, err := New("type Query { books: [Book!]! } type Book { id: ID! title: String }", Options{Resolvers: map[string]Resolver{
		"Query.books": func(ctx context.Context, _ Field) (any, error) {
			lookup := Deferred(ctx, []string{"2", "1", "2"}, func(_ context.Context, keys []string) (Object, error) {
				calls++
				if !slices.Equal(keys, []string{"2", "1"}) {
					t.Fatal(keys)
				}
				return Object{"2": "Blue"}, nil
			})
			return []Object{{"id": "2", "load": lookup}, {"id": "1", "load": lookup}}, nil
		},
		"Book.title": func(_ context.Context, f Field) (any, error) {
			return f.Parent["load"].(func(string) (any, error))(f.Parent["id"].(string))
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for i, q := range []string{"{ books { id } }", "{ books { title } }", "{ books { title } }"} {
		result := s.Execute(t.Context(), Request{Query: q})
		if calls != i || result["errors"] != nil {
			t.Fatal(calls, result)
		}
		if i > 0 {
			books := result["data"].(Object)["books"].([]any)
			if books[0].(Object)["title"] != "Blue" || books[1].(Object)["title"] != nil {
				t.Fatal(result)
			}
		}
	}
}

package graphqlserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/language"
	"net/http/httptest"
	"strings"
	"testing"
)

type memoryStore map[string]string

func (m memoryStore) Get(h string) (string, bool) { q, ok := m[h]; return q, ok }
func (m memoryStore) Put(h, q string)             { m[h] = q }
func TestTransport(t *testing.T) {
	schema, err := New("type Query { x: Int } type Mutation { set: Int }", Options{})
	if err != nil {
		t.Fatal(err)
	}
	cache := memoryStore{}
	server := Server{Schema: schema, Batch: true, Root: Object{"x": 4}, Persisted: cache}
	send := func(method, url, body string) string {
		req := httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		server.ServeHTTP(w, req)
		return strings.TrimSpace(w.Body.String())
	}
	if got := send("GET", "/graphql?query=%7Bx%7D", ""); got != `{"data":{"x":4}}` {
		t.Fatal(got)
	}
	if got := send("GET", "/graphql?query=mutation%7Bset%7D", ""); !strings.Contains(got, "GET supports only query") {
		t.Fatal(got)
	}
	if got := send("POST", "/graphql", `[{"query":"{x}"},{"query":"{y:x}"}]`); got != `[{"data":{"x":4}},{"data":{"y":4}}]` {
		t.Fatal(got)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256([]byte("{x}")))
	for _, q := range []string{"{x}", ""} {
		body, _ := json.Marshal(Object{"query": q, "extensions": Object{"persistedQuery": Object{"sha256Hash": hash}}})
		if got := send("POST", "/graphql", string(body)); got != `{"data":{"x":4}}` {
			t.Fatal(got)
		}
	}
}

func TestResolution(t *testing.T) {
	count := 0
	options := Options{Resolvers: map[string]Resolver{
		"Query.node": func(_ context.Context, f Field) (any, error) {
			count++
			return Object{"__typename": "Book", "title": f.Arguments["title"]}, nil
		},
		"Book.private": func(context.Context, Field) (any, error) { return nil, errors.New("private detail") },
	}}
	s, err := New("interface Node {title:String} type Book implements Node {title:String private:String} type Query{node(title:String):Node}", options)
	if err != nil {
		t.Fatal(err)
	}
	got := s.Execute(t.Context(), Request{Query: `{ node(title:"a"){title} node(title:"a"){... on Book {secret:private}} }`})
	data, _ := json.Marshal(got)
	if count != 1 || strings.Contains(string(data), "private detail") || !strings.Contains(string(data), `"path":["node","secret"]`) || !strings.Contains(string(data), `"title":"a"`) {
		t.Fatal(string(data))
	}
}

func TestPolicy(t *testing.T) {
	s, err := New("type Query { nested: Query x: Int }", Options{Depth: 2, DisableIntrospection: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"{nested{nested{x}}}", "{__schema{queryType{name}}}", "{...F} fragment F on Query{...F}", strings.Repeat(" ", 65537), "{" + strings.Repeat("x ", 150) + "}"} {
		if result := s.Execute(t.Context(), Request{Query: q}); result["errors"] == nil {
			t.Fatal(result)
		}
	}
}

func TestScalarAndMiddleware(t *testing.T) {
	schema, err := New("scalar Label type Query {text:Label}", Options{
		Scalars: map[string]func(any) (any, error){"Label": func(v any) (any, error) { return strings.ToUpper(v.(string)), nil }},
		Middleware: []func(Resolver) Resolver{func(next Resolver) Resolver {
			return func(ctx context.Context, f Field) (any, error) {
				if f.Parent["allowed"] != true {
					return nil, ClientError{Message: "Unauthorized"}
				}
				return next(ctx, f)
			}
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(schema.SDL(), "scalar Label") {
		t.Fatal(schema.SDL())
	}
	if result := schema.Execute(t.Context(), Request{Query: "{text}"}); result["errors"] == nil {
		t.Fatal(result)
	}
	result := schema.Execute(t.Context(), Request{Query: "{text}", Root: Object{"text": "tea", "allowed": true}})
	if result["data"].(Object)["text"] != "TEA" {
		t.Fatal(result)
	}
}

func TestDepthAndComplexity(t *testing.T) {
	schema, err := New("type Query { node:Query id:ID }", Options{Complexity: 2})
	if err != nil {
		t.Fatal(err)
	}
	result := schema.Execute(t.Context(), Request{Query: "{node { id } id}"})
	if result["errors"].([]Object)[0]["message"] != "Max query complexity should be 2 but got 3." {
		t.Fatal(result)
	}
}

func TestScalarInput(t *testing.T) {
	schema, err := New("scalar Key type Query {lookup(key:Key):Int}", Options{Literals: map[string]func(*language.Node) string{
		"Key": func(v *language.Node) string {
			if v.Kind != "StringValue" {
				return "Use a string."
			}
			return ""
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res := schema.Execute(t.Context(), Request{Query: "{lookup(key:5)}"}); res["errors"] == nil {
		t.Fatal(res)
	}
}

func TestSubscriptionRule(t *testing.T) {
	schema, err := New("type Query { x:Int } type Subscription {x:Int y:Int}", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res := schema.Execute(t.Context(), Request{Query: "subscription {x ...F} fragment F on Subscription {x}"}); res["errors"] != nil {
		t.Fatal(res)
	}
	for _, q := range []string{"subscription {x y}", "subscription {x @skip(if:true)}"} {
		if res := schema.Execute(t.Context(), Request{Query: q}); res["errors"] == nil {
			t.Fatal(res)
		}
	}
}

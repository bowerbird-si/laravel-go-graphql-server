package laravelgraphql

import (
	"context"
	"fmt"
	g "github.com/bowerbird-si/laravel-go-graphql-server"
	"go.laravel.com/routing"
	"go.opentelemetry.io/otel/trace/noop"
	"path/filepath"
	"testing"
)

func TestMake(t *testing.T) {
	dir := t.TempDir()
	for i, kind := range []string{"query", "mutation", "input", "field", "enum", "type", "interface", "union", "middleware", "executionMiddleware", "schemaConfig", "scalar"} {
		name := fmt.Sprintf("Example%d", i)
		if _, err := Make(dir, "make:graphql:"+kind, name, kind == "input"); err != nil {
			t.Fatal(err)
		}
		if _, err := Make(dir, kind, name, false); err == nil {
			t.Fatal("overwritten")
		}
	}
	if _, err := Make(dir, "type", "../bad", false); err == nil {
		t.Fatal("invalid name")
	}
	path := filepath.Join(dir, "graphql.json")
	if err := Publish(path); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err != nil {
		t.Fatal(err)
	}
}
func TestProvider(t *testing.T) {
	p := New(Config{})
	p.AddType("Contact", "input Contact { email:String }")
	field := Field{Signature: "(users:[Contact!]):String", Aliases: map[string]string{"users.*.email": "address"}, Rules: []Check{func(_ context.Context, args g.Object) (map[string][]string, error) {
		if args["users"] == nil {
			return map[string][]string{"users": {"Required"}}, nil
		}
		return nil, nil
	}}, Messages: map[string]string{"users": "Missing users"}, Resolve: func(_ context.Context, info g.Field) (any, error) {
		return info.Arguments["users"].([]any)[0].(g.Object)["address"], nil
	}}
	p.AddSchema("default", SchemaConfig{Types: []string{"Contact"}, Methods: []string{"GET", "POST"}, Queries: map[string]Field{"contact": field, "hidden": {Signature: ":String", Privacy: func(context.Context, g.Field) bool { return false }}}, Tracer: noop.NewTracerProvider().Tracer("test")})
	if err := p.Register(routing.New()); err != nil {
		t.Fatal(err)
	}
	got, err := p.Query(t.Context(), "", g.Request{Query: `{ contact(users:[{email:"tea"}]) hidden }`})
	if err != nil || got["errors"] != nil || got["data"].(g.Object)["contact"] != "tea" {
		t.Fatal(got, err)
	}
	got, err = p.Query(t.Context(), "default", g.Request{Query: "{ contact }"})
	if err != nil || got["errors"] == nil {
		t.Fatal(got, err)
	}
}

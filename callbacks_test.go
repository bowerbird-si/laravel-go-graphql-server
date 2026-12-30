package graphqlserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/language"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestNestedLists(t *testing.T) {
	pending, flushes := 0, 0
	s, err := New("type Query { rows: [[Row!]!]! } type Row { value: Int! }", Options{Resolvers: map[string]Resolver{"Row.value": func(_ context.Context, f Field) (any, error) {
		pending++
		return Later(func(context.Context) (any, error) {
			if pending > 0 {
				if pending != 3 {
					t.Fatal(pending)
				}
				flushes++
				pending = 0
			}
			return f.Parent["n"], nil
		}), nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	got := s.ExecuteJSON(t.Context(), Request{Query: "{rows{value}}", Root: Object{"rows": [][]Object{{{"n": 1}, {"n": 2}}, {{"n": 3}}}}})
	if flushes != 1 || string(got) != `{"data":{"rows":[[{"value":1},{"value":2}],[{"value":3}]]}}` {
		t.Fatal(flushes, string(got))
	}
}
func TestFieldPolicies(t *testing.T) {
	sdl := "interface Node { value:Int } type Row implements Node { value:Int } type Query{ row:Node }"
	deny := func(context.Context, Field) (bool, error) { return false, nil }
	if _, err := New(sdl, Options{Policies: map[string][]Policy{"Node.unknown": {deny}}}); err == nil {
		t.Fatal("expected configuration error")
	}
	s, err := New(sdl, Options{ResolveType: map[string]func(context.Context, Object) string{"Node": func(context.Context, Object) string { return "Row" }}, IsTypeOf: map[string]func(context.Context, Object) bool{"Row": func(context.Context, Object) bool { return true }}, Policies: map[string][]Policy{"Node.value": {deny}, "Row.value": {func(context.Context, Field) (bool, error) { return true, nil }}}, Resolvers: map[string]Resolver{"Query.row": func(_ context.Context, f Field) (any, error) {
		if !f.LookAhead().Has("value") || f.GetFieldSelection(0)["value"] != true {
			t.Error(f.Plan)
		}
		return Object{"value": 1}, nil
	}, "Row.value": func(context.Context, Field) (any, error) { t.Error("private field"); return nil, nil }}})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 30 {
				got := s.ExecuteJSON(t.Context(), Request{Query: "{row{...F}} fragment F on Node {a:value}"})
				if string(got) != `{"data":{"row":{"a":null}}}` {
					t.Error(string(got))
				}
			}
		})
	}
	wg.Wait()
}
func TestFieldOptions(t *testing.T) {
	calls := 0
	s, err := New("", Options{LoadTypes: []string{"Query"}, TypeLoader: func(string) (string, error) { return "type Query{x(n:Int):Int other:Int}", nil }, Visible: func(_, k string) bool { return k != "other" }, Resolvers: map[string]Resolver{"Query.x": func(context.Context, Field) (any, error) { return nil, errors.New("private") }}, FieldComplexity: map[string]func(int, Object) int{"Query.x": func(_ int, args Object) int { n, _ := args["n"].(int64); return int(n) }}, Report: func(_ context.Context, path []any, err error) {
		if path[0] != "x" || err.Error() != "private" {
			t.Error(err)
		}
		calls++
	}, ErrorFormatter: func(item Object) Object { item["extensions"] = Object{"code": 1}; return item }, ErrorsHandler: func(items []Object) []Object { return items }})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s.SDL(), "other") {
		t.Fatal(s.SDL())
	}
	if out := string(s.ExecuteJSON(t.Context(), Request{Query: "{x(n:501)}"})); !strings.Contains(out, "complexity") {
		t.Fatal(out)
	}
	if out := string(s.ExecuteJSON(t.Context(), Request{Query: "{x x}"})); calls != 1 || !strings.Contains(out, `"code":1`) || strings.Count(out, "column") != 2 {
		t.Fatal(out)
	}
	if _, err := New("type Query{x:Int}", Options{Depth: 33}); err == nil {
		t.Fatal("depth")
	}
}
func TestInputValues(t *testing.T) {
	s, err := New("scalar JSON input In{e:Float!=1.5} type Query{echo(a:Int!=5,i:In,l:[In!],j:JSON,id:ID):JSON}", Options{Resolvers: map[string]Resolver{"Query.echo": func(_ context.Context, f Field) (any, error) { return f.Arguments, nil }}})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"query($v:Int){echo(a:$v)}", "query($v:Float){echo(i:{e:$v})}", "query($v:In={}){echo(l:[$v])}"} {
		got := s.ExecuteJSON(t.Context(), Request{Query: q, Variables: Object{"v": nil}})
		if !strings.Contains(string(got), `"path":["echo"]`) {
			t.Fatal(string(got))
		}
	}
	for _, suffix := range []string{"", " {}"} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(`{"query":"query($v:JSON,$i:ID){echo(j:$v,id:$i)}","variables":{"v":99999999999999999999,"i":1234567890123456789}}`+suffix))
		r.Header.Set("Content-Type", "application/json")
		got, _ := json.Marshal(Server{Schema: s}.Handle(r))
		if (suffix == "") != (strings.Contains(string(got), `"id":"1234567890123456789"`) && strings.Contains(string(got), "99999999999999999999")) {
			t.Fatal(string(got))
		}
	}
}
func TestSyntaxHelpers(t *testing.T) {
	s, err := New("enum Color{RED GREEN} input In{color:Color!} type Query{x(i:In):Int}", Options{})
	if err != nil {
		t.Fatal(err)
	}
	typ, _ := language.ParseType("In", language.Options{})
	n, err := s.ASTFromValue(typ, Object{"color": "GREEN"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.ValueFromAST(typ, n, nil)
	if err != nil || v.(Object)["color"] != "GREEN" {
		t.Fatal(v, err)
	}
	doc, _ := language.Parse("{x(i:{color:RED})}", language.Options{})
	visited := false
	s.VisitWithTypeInfo(doc, func(n *node, _ bool, info TypeInfo) language.Action {
		if n.Kind == "Field" {
			visited = true
			if name(info.Type) != "Int" {
				t.Error(info)
			}
		}
		return language.Continue
	})
	count := 0
	language.VisitInParallel(doc, func(*node, bool) language.Action { return language.Stop }, func(*node, bool) language.Action { count++; return language.Continue })
	n, err = language.FromArray(Object{"kind": "Field", "name": Object{"kind": "Name", "value": "x"}})
	if err != nil || name(n) != "x" || count < 3 || !visited {
		t.Fatal(n, count, visited)
	}
}

func TestServerOptions(t *testing.T) {
	schema, err := New("type Query{x:Int}", Options{RejectUnusedVariables: true})
	if err != nil {
		t.Fatal(err)
	}
	s := Server{Schema: schema, Persisted: memoryStore{"docs:x": "{x}"}, Root: Object{"x": 4}, Batch: true, MaxBatchSize: 1}
	get := httptest.NewRequest("GET", "/?queryId=x", nil)
	if !strings.Contains(fmt.Sprint(s.Handle(get)), "not supported") {
		t.Fatal("queryId")
	}
	s.QueryIDPrefix = "docs:"
	if string(s.Handle(get).(json.RawMessage)) != `{"data":{"x":4}}` {
		t.Fatal("prefix")
	}
	if CheckCSRF(get) == "" {
		t.Fatal("GET")
	}
	req := httptest.NewRequest("POST", "/", strings.NewReader(`[{"query":"{x}"},{"query":"{x}"}]`))
	req.Header.Set("Content-Type", "application/json")
	if CheckCSRF(req) != "" || !strings.Contains(fmt.Sprint(s.Handle(req)), "Invalid") {
		t.Fatal("JSON")
	}
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	if CheckCSRF(req) == "" {
		t.Fatal("site")
	}
	if out := string(schema.ExecuteJSON(t.Context(), Request{Query: "{x}", Variables: Object{"other": 1}})); !strings.Contains(out, "not consumed: other") {
		t.Fatal(out)
	}
}

func TestSharedArguments(t *testing.T) {
	schema, err := New("scalar JSON type Query{x(values:[JSON]):Int}", Options{ExecutionBudget: 32})
	if err != nil {
		t.Fatal(err)
	}
	req := Request{Query: "query($v:JSON){x(values:[$v,$v,$v])}", Variables: Object{"v": []any{Object{"n": 1}, Object{"n": 2}, Object{"n": 3}, Object{"n": 4}, Object{"n": 5}}}}
	if out := string(schema.ExecuteJSON(t.Context(), req)); !strings.Contains(out, "execution_budget") {
		t.Fatal(out)
	}
	if out := string(schema.ExecuteJSON(t.Context(), Request{Query: "{__schema{queryType{name}}}"})); !strings.Contains(out, `"name":"Query"`) {
		t.Fatal(out)
	}
}

func TestLookAheadCounter(t *testing.T) {
	s, err := New("type Query{row:Row} type Row{x:Int}", Options{Resolvers: map[string]Resolver{"Query.row": func(_ context.Context, f Field) (any, error) {
		if f.LookAhead().Visits != 3 || len(f.Plan.Children) != 1 {
			t.Error(f.Plan)
		}
		return Object{"x": 1}, nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Execute(t.Context(), Request{Query: "{row{x ...F}} fragment F on Row{x}"}); got["data"] == nil {
		t.Fatal(got)
	}
}
func TestOperationDefaults(t *testing.T) {
	size := func(a Object) int { return int(a["n"].(int64) + a["p"].(Object)["first"].(int64)) }
	s, err := New("input P{first:Int=3} type Query{x(n:Int=4,p:P={}):Int}", Options{Complexity: 10, FieldComplexity: map[string]func(int, Object) int{"Query.x": func(_ int, a Object) int { return size(a) }}, Resolvers: map[string]Resolver{"Query.x": func(_ context.Context, f Field) (any, error) { return size(f.Arguments), nil }}})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"query($n:Int=9){x(n:$n)}", "query($p:P={first:8}){x(p:$p)}", "query($n:Int=8){x(p:{first:$n})}"} {
		if got := s.Execute(t.Context(), Request{Query: q}); !strings.Contains(fmt.Sprint(got), "got 12.") {
			t.Fatal(got)
		}
	}
	req := httptest.NewRequest("POST", "/", strings.NewReader(`[{"query":"{x}"},{"query":"query($p:P){x(p:$p)}","variables":{"p":{"first":3}}}]`))
	req.Header.Set("Content-Type", "application/json")
	out := (Server{Schema: s, Batch: true}).Handle(req)
	b, _ := json.Marshal(out)
	if !strings.Contains(string(b), "should be 3 but got 7.") {
		t.Fatal(string(b))
	}
}
func TestObjectResolver(t *testing.T) {
	if _, err := New("interface Node{x:Int} type Query implements Node{x:Int}", Options{Resolvers: map[string]Resolver{"Node.x": func(context.Context, Field) (any, error) { return 1, nil }}}); err == nil {
		t.Fatal("expected object field")
	}
	var logged error
	s, err := New("type Query{x:Int}", Options{Report: func(_ context.Context, _ []any, err error) { logged = err }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.Execute(ctx, Request{Query: "{x}"})
	if logged == nil || logged.Error() != context.Canceled.Error() {
		t.Fatal(logged)
	}
}

func TestBatchWork(t *testing.T) {
	schema, err := New("type Query{x:Int}", Options{ExecutionBudget: 8})
	if err != nil {
		t.Fatal(err)
	}
	server := Server{Schema: schema, Batch: true, Root: Object{"x": 1}}
	req := httptest.NewRequest("POST", "/", strings.NewReader(`[{"query":"{x}"},{"query":"{x}"},{"query":"{x}"},{"query":"{x}"},{"query":"{x}"}]`))
	req.Header.Set("Content-Type", "application/json")
	b, _ := json.Marshal(server.Handle(req))
	if !strings.HasPrefix(string(b), `[{"data":{"x":1}}`) || !strings.Contains(string(b), "execution_budget") {
		t.Fatal(string(b))
	}
}

func TestIntrospectionAllowance(t *testing.T) {
	doc, err := os.ReadFile("tests/reference/introspection.graphql")
	if err != nil {
		t.Fatal(err)
	}
	var sdl strings.Builder
	sdl.WriteString("type Query{x:Int t:T0} ")
	for i := range 500 {
		fmt.Fprintf(&sdl, `"Application model %d" type T%d{`, i, i)
		for j := range 12 {
			fmt.Fprintf(&sdl, `"Describes field %d." f%d(a:Int=1 b:[Int!]):[T%d!]! `, j, j, (i*7+j)%500)
		}
		sdl.WriteString("} ")
	}
	schema, err := New(sdl.String(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	out := schema.Execute(t.Context(), Request{Query: string(doc)})
	if out["errors"] != nil {
		t.Fatal(out["errors"])
	}
	schema, err = New("type Query{x:Int}", Options{IntrospectionBudget: 1})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/", strings.NewReader(`[{"query":"{__schema{queryType{name}}}"},{"query":"{x}"}]`))
	req.Header.Set("Content-Type", "application/json")
	b, _ := json.Marshal((Server{Schema: schema, Batch: true, Root: Object{"x": 1}}).Handle(req))
	if !strings.Contains(string(b), "introspection_budget") || !strings.Contains(string(b), "whole batch") || !strings.Contains(string(b), `"x":1`) {
		t.Fatal(string(b))
	}
	budget := &batchBudget{work: 100, meta: 100, complexity: 10, validation: 1}
	for range 2 {
		if v := schema.Execute(t.Context(), Request{Query: "{x}", batch: budget}); !strings.Contains(fmt.Sprint(v), "Validation budget") {
			t.Fatal(v)
		}
	}
}

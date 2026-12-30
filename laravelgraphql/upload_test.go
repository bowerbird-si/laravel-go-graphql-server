package laravelgraphql

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	g "github.com/bowerbird-si/laravel-go-graphql-server"
	"go.laravel.com/auth"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http/httptest"
	"testing"
)

type member struct{ id string }

func (m member) AuthIdentifier() string  { return m.id }
func (member) AuthPassword() string      { return "" }
func (member) AuthRememberToken() string { return "" }

func TestUploadRoute(t *testing.T) {
	p := New(Config{})
	p.AddSchema("default", SchemaConfig{CsrfGuard: true, SDL: "scalar Upload input Input{file:Upload!} type Query{x:Int}", Mutations: map[string]Field{"save": {Signature: "(file:Upload,files:[Upload!],input:Input):String", Authorize: func(ctx context.Context, _ g.Field) bool {
		u := auth.User[member](ctx)
		return RequestFrom(ctx) != nil && u != nil && u.id == "7"
	}, Resolve: func(_ context.Context, f g.Field) (any, error) {
		var result string
		add := func(v any) { file := v.(g.Upload); result += file.Name + string(file.Data) }
		if v := f.Arguments["file"]; v != nil {
			add(v)
		}
		if v := f.Arguments["files"]; v != nil {
			for _, item := range v.([]any) {
				add(item)
			}
		}
		if v := f.Arguments["input"]; v != nil {
			add(v.(g.Object)["file"])
		}
		return result, nil
	}}}})
	router := routing.New()
	if err := p.Register(router); err != nil {
		t.Fatal(err)
	}
	handler, err := router.Handler()
	if err != nil {
		t.Fatal(err)
	}
	kernel := web.Kernel{Handler: handler, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, tc := range []struct{ query, vars, paths, want string }{
		{"mutation($x:Upload!){save(file:$x)}", `{"x":null}`, `{"0":["variables.x"]}`, "0tea"},
		{"mutation($x:[Upload!]){save(files:$x)}", `{"x":[null,null]}`, `{"0":["variables.x.0"],"1":["variables.x.1"]}`, "0tea1tea"},
		{"mutation($x:Input){save(input:$x)}", `{"x":{"file":null}}`, `{"0":["variables.x.file"]}`, "0tea"},
	} {
		for _, header := range []bool{false, true} {
			var b bytes.Buffer
			writer := multipart.NewWriter(&b)
			writer.WriteField("operations", fmt.Sprintf(`{"query":%q,"variables":%s}`, tc.query, tc.vars))
			writer.WriteField("map", tc.paths)
			for i := 0; i < len(tc.want)/4; i++ {
				key := fmt.Sprint(i)
				file, err := writer.CreateFormFile(key, key)
				if err != nil {
					t.Fatal(err)
				}
				file.Write([]byte("tea"))
			}
			writer.Close()
			req := httptest.NewRequest("POST", "/graphql", &b)
			req = req.WithContext(auth.WithUser(req.Context(), &member{"7"}))
			req.Header.Set("Content-Type", writer.FormDataContentType())
			if header {
				req.Header.Set("X-Requested-With", "test")
			}
			w := httptest.NewRecorder()
			kernel.ServeHTTP(w, req)
			var response struct {
				Data    struct{ Save string }
				Message string
			}
			if json.Unmarshal(w.Body.Bytes(), &response) != nil || header && response.Data.Save != tc.want || !header && (response.Message == "" || w.Code != 400) {
				t.Fatal(w.Code, w.Body.String())
			}
		}
	}
}

func TestRegisteredHTTP(t *testing.T) {
	p := New(Config{})
	p.AddSchema("default", SchemaConfig{Batch: true, Methods: []string{"GET", "POST"}, Queries: map[string]Field{"path": {Signature: ":String", Resolve: func(ctx context.Context, _ g.Field) (any, error) { return RequestFrom(ctx).URL.Path, nil }}}})
	router := routing.New()
	if err := p.Register(router); err != nil {
		t.Fatal(err)
	}
	handler, err := router.Handler()
	if err != nil {
		t.Fatal(err)
	}
	kernel := web.Kernel{Handler: handler, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, tc := range []struct{ method, path, body, want string }{
		{"GET", "/graphql?query=%7Bpath%7D", "", `{"data":{"path":"/graphql"}}`},
		{"POST", "/graphql/default", `[{"query":"{path}"}]`, `[{"data":{"path":"/graphql/default"}}]`},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		kernel.ServeHTTP(w, req)
		if w.Code != 200 || w.Body.String() != tc.want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestUploadSize(t *testing.T) {
	p := New(Config{})
	p.AddSchema("default", SchemaConfig{RouteMiddleware: []web.Middleware{web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
		limits := r.Limits()
		limits.Body = 6 << 20
		r.SetLimits(limits)
		return next(r)
	})}, MaxUploadBytes: 6 << 20, MaxUploadFiles: 1, SDL: "scalar Upload type Query{x:Int}", Mutations: map[string]Field{"size": {Signature: "(file:Upload!):Int", Resolve: func(_ context.Context, f g.Field) (any, error) { return len(f.Arguments["file"].(g.Upload).Data), nil }}}})
	router := routing.New()
	if err := p.Register(router); err != nil {
		t.Fatal(err)
	}
	handler, err := router.Handler()
	if err != nil {
		t.Fatal(err)
	}
	kernel := web.Kernel{Handler: handler, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	var b bytes.Buffer
	writer := multipart.NewWriter(&b)
	writer.WriteField("operations", `{"query":"mutation($x:Upload!){size(file:$x)}","variables":{"x":null}}`)
	writer.WriteField("map", `{"0":["variables.x"]}`)
	file, err := writer.CreateFormFile("0", "large.txt")
	if err != nil {
		t.Fatal(err)
	}
	file.Write(make([]byte, 5<<20))
	writer.Close()
	req := httptest.NewRequest("POST", "/graphql", &b)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	kernel.ServeHTTP(w, req)
	if w.Body.String() != `{"data":{"size":5242880}}` {
		t.Fatal(w.Code, w.Body.String())
	}
}

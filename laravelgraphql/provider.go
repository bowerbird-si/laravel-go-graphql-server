package laravelgraphql

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/internal/scaffold"
	"maps"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"

	g "github.com/bowerbird-si/laravel-go-graphql-server"
	"go.laravel.com/routing"
	"go.laravel.com/validation"
	"go.laravel.com/web"
	"go.opentelemetry.io/otel/trace"
)

// Config is the publishable portion of the service provider configuration.
type Config struct {
	Prefix  string                  `json:"prefix"`
	Default string                  `json:"default_schema"`
	Types   map[string]string       `json:"types"`
	Schemas map[string]SchemaConfig `json:"schemas"`
}

// SchemaConfig combines public route settings with application callbacks.
type SchemaConfig struct {
	IntrospectionBudget   int                                `json:"introspection_budget,omitempty"`
	MaxUploadBytes        int64                              `json:"max_upload_bytes,omitempty"`
	MaxUploadFiles        int                                `json:"max_upload_files,omitempty"`
	MaxBatchSize          int                                `json:"max_batch_size,omitempty"`
	ExecutionBudget       int                                `json:"execution_budget,omitempty"`
	Headers               map[string]string                  `json:"headers,omitempty"`
	Pretty                bool                               `json:"pretty_json,omitempty"`
	EscapeHTML            bool                               `json:"escape_html,omitempty"`
	QueryIDPrefix         string                             `json:"query_id_prefix,omitempty"`
	CsrfGuard             bool                               `json:"csrf_guard,omitempty"`
	RejectUnusedVariables bool                               `json:"reject_unused_variables,omitempty"`
	APQTTL                int                                `json:"apq_ttl,omitempty"`
	APQDriver             string                             `json:"apq_driver,omitempty"`
	StoreFactory          func(string, int) (g.Store, error) `json:"-"`
	SDL                   string                             `json:"sdl"`
	Methods               []string                           `json:"method,omitempty"`
	Types                 []string                           `json:"types,omitempty"`
	Batch                 bool                               `json:"batch,omitempty"`
	Introspection         bool                               `json:"introspection,omitempty"`
	Depth                 int                                `json:"query_max_depth,omitempty"`
	Complexity            int                                `json:"query_max_complexity,omitempty"`
	Fields                map[string]Field                   `json:"-"`
	Queries, Mutations    map[string]Field                   `json:"-"`
	RouteMiddleware       []web.Middleware                   `json:"-"`
	Execution             []Middleware                       `json:"-"`
	Store                 g.Store                            `json:"-"`
	Options               g.Options                          `json:"-"`
	Tracer                trace.Tracer                       `json:"-"`
}

// Handler returns the serializable response of a single HTTP request.
type Handler func(*http.Request) any

// Middleware wraps the execution of a schema.
type Middleware func(Handler) Handler

// Check returns validation messages for public input paths.
type Check func(context.Context, g.Object) (map[string][]string, error)

// Field defines a query, mutation or object field resolver.
type Field struct {
	AuthorizationMessage string
	ValidationAttributes map[string]string
	Signature            string
	Alias                string
	Aliases              map[string]string
	Privacy, Authorize   func(context.Context, g.Field) bool
	Rules                []Check
	Messages             map[string]string
	Resolve              g.Resolver
}

// Laravel validates typed arguments using the application's Laravel rules.
func Laravel[T any](bind func(g.Object) *T) Check {
	return func(ctx context.Context, args g.Object) (map[string][]string, error) {
		problems, err := validation.Validate(ctx, bind(args))
		if err != nil {
			return nil, err
		}
		out := map[string][]string{}
		for k, msgs := range problems.All() {
			out[k] = msgs
		}
		return out, nil
	}
}

// AliasArguments applies dotted aliases to a copy, including list elements at *.
func AliasArguments(args g.Object, aliases map[string]string) g.Object {
	var rename func(any, string) any
	rename = func(v any, path string) any {
		switch t := v.(type) {
		case g.Object:
			out := g.Object{}
			for k, item := range t {
				dest := k
				if alias := aliases[path+k]; alias != "" {
					dest = alias
				}
				out[dest] = rename(item, path+k+".")
			}
			return out
		case []any:
			out := make([]any, len(t))
			for i, item := range t {
				out[i] = rename(item, path+"*.")
			}
			return out
		}
		return v
	}
	return rename(args, "").(g.Object)
}

// Resolver enforces privacy, authorization and validation before applying aliases.
func (f Field) Resolver() g.Resolver {
	return func(ctx context.Context, info g.Field) (any, error) {
		if ok, err := f.check(ctx, info); !ok || err != nil {
			return nil, err
		}
		return f.resolve(ctx, info)
	}
}
func (f Field) check(ctx context.Context, info g.Field) (bool, error) {
	if f.Privacy != nil && !f.Privacy(ctx, info) {
		return false, nil
	}
	if f.Authorize != nil && !f.Authorize(ctx, info) {
		msg := f.AuthorizationMessage
		if msg == "" {
			msg = "Unauthorized"
		}
		return false, g.ClientError{Message: msg, Extensions: g.Object{"category": "authorization"}}
	}
	issues := map[string][]string{}
	for _, rule := range f.Rules {
		messages, err := rule(ctx, info.Arguments)
		if err != nil {
			return false, err
		}
		for k, list := range messages {
			if msg := f.Messages[k]; msg != "" {
				list = []string{msg}
			}
			if len(list) > 0 {
				label := f.ValidationAttributes[k]
				if label == "" {
					label = k
				}
				for _, msg := range list {
					msg = strings.ReplaceAll(msg, ":attribute", label)
					issues[k] = append(issues[k], strings.ReplaceAll(msg, "The "+k+" ", "The "+label+" "))
				}
			}
		}
	}
	if len(issues) > 0 {
		return false, g.ClientError{Message: "validation", Extensions: g.Object{"category": "validation", "validation": issues}}
	}
	return true, nil
}
func (f Field) resolve(ctx context.Context, info g.Field) (any, error) {
	if len(f.Aliases) > 0 {
		info.Arguments = AliasArguments(info.Arguments, f.Aliases)
	}
	if f.Resolve != nil {
		return f.Resolve(ctx, info)
	}
	key := info.Name
	if f.Alias != "" {
		key = f.Alias
	}
	return info.Parent[key], nil
}

// GraphQL owns a schema and type registry. Configure it before serving requests.
type GraphQL struct {
	mu      sync.Mutex
	config  Config
	servers map[string]g.Server
}

// New builds a registry. Call Register after attaching any application resolvers.
func New(config Config) *GraphQL {
	if config.Prefix == "" {
		config.Prefix = "graphql"
	}
	if config.Default == "" {
		config.Default = "default"
	}
	if config.Types == nil {
		config.Types = map[string]string{}
	}
	if config.Schemas == nil {
		config.Schemas = map[string]SchemaConfig{}
	}
	return &GraphQL{config: config, servers: map[string]g.Server{}}
}

// Load reads a published JSON configuration.
func Load(path string) (Config, error) {
	var c Config
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &c)
	}
	return c, err
}

// Publish creates a starter configuration without replacing application files.
func Publish(path string) error { return scaffold.Publish(path) }

// Make writes a Go declaration for one of Rebing's GraphQL commands.
func Make(dir, command, name string, oneOf bool) (string, error) {
	return scaffold.Make(dir, command, name, oneOf)
}

// AddType registers an SDL definition and clears dependent schemas.
func (p *GraphQL) AddType(name, sdl string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.config.Types[name] = sdl
	clear(p.servers)
}

// Type looks up a registered type definition.
func (p *GraphQL) Type(name string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.config.Types[name]
}

// ClearType removes a registered type.
func (p *GraphQL) ClearType(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.config.Types, name)
	clear(p.servers)
}

// AddSchema registers a schema configuration.
func (p *GraphQL) AddSchema(name string, c SchemaConfig) {
	p.mu.Lock()
	defer p.mu.Unlock()

	p.config.Schemas[name] = c
	delete(p.servers, name)
}

// ClearSchema discards a cached instance.
func (p *GraphQL) ClearSchema(name string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.servers, name)
}

// Schema returns the cached executable server for a configured schema.
func (p *GraphQL) Schema(name string) (g.Server, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if name == "" {
		name = p.config.Default
	}
	if server, ok := p.servers[name]; ok {
		return server, nil
	}
	c, ok := p.config.Schemas[name]
	if !ok {
		return g.Server{}, fmt.Errorf("unknown GraphQL schema %q", name)
	}
	sdl := c.SDL
	for _, k := range c.Types {
		def, ok := p.config.Types[k]
		if !ok {
			return g.Server{}, fmt.Errorf("unknown GraphQL type %q", k)
		}
		sdl += "\n" + def
	}
	opt := c.Options
	opt.DisableIntrospection = !c.Introspection
	if c.Depth != 0 {
		opt.Depth = c.Depth
	}
	if c.Complexity != 0 {
		opt.Complexity = c.Complexity
	}
	if c.MaxBatchSize < 0 || c.MaxBatchSize > 10 || c.APQTTL < 0 {
		return g.Server{}, fmt.Errorf("expected max_batch_size 1..10 and positive apq_ttl")
	}
	if c.MaxUploadBytes < 0 || c.MaxUploadFiles < 0 || c.MaxUploadFiles > 10 {
		return g.Server{}, fmt.Errorf("expected positive max_upload_bytes and max_upload_files in 1..10")
	}
	if c.IntrospectionBudget != 0 {
		opt.IntrospectionBudget = c.IntrospectionBudget
	}
	if c.ExecutionBudget != 0 {
		opt.ExecutionBudget = c.ExecutionBudget
	}
	opt.RejectUnusedVariables = opt.RejectUnusedVariables || c.RejectUnusedVariables
	opt.Policies = map[string][]g.Policy{}
	for key, list := range c.Options.Policies {
		opt.Policies[key] = append([]g.Policy{}, list...)
	}
	bind := func(key string, f Field) {
		opt.Policies[key] = append(opt.Policies[key], f.check)
		if f.Resolve != nil || f.Alias != "" || len(f.Aliases) > 0 {
			opt.Resolvers[key] = f.resolve
		}
	}
	opt.Resolvers = map[string]g.Resolver{}
	for k, v := range c.Options.Resolvers {
		opt.Resolvers[k] = v
	}
	for k, field := range c.Fields {
		bind(k, field)
	}
	for _, root := range []struct {
		name   string
		fields map[string]Field
	}{{"Query", c.Queries}, {"Mutation", c.Mutations}} {
		if len(root.fields) == 0 {
			continue
		}
		var lines []string
		for k, f := range root.fields {
			lines = append(lines, k+f.Signature)
			bind(root.name+"."+k, f)
		}
		sort.Strings(lines)
		sdl += "\ntype " + root.name + " { " + strings.Join(lines, "\n") + " }"
	}
	if c.Tracer != nil {
		opt.Middleware = append(opt.Middleware, func(next g.Resolver) g.Resolver {
			return func(ctx context.Context, f g.Field) (any, error) {
				ctx, span := c.Tracer.Start(ctx, f.Type+"."+f.Name)
				defer span.End()
				return next(ctx, f)
			}
		})
	}
	schema, err := g.New(sdl, opt)
	if err != nil {
		return g.Server{}, err
	}
	store := c.Store
	if c.StoreFactory != nil {
		store, err = c.StoreFactory(c.APQDriver, c.APQTTL)
		if err != nil {
			return g.Server{}, err
		}
	} else if c.APQTTL != 0 || c.APQDriver != "" {
		return g.Server{}, fmt.Errorf("configure StoreFactory for APQ settings")
	}
	headers := http.Header{}
	for k, v := range c.Headers {
		headers.Set(k, v)
	}
	server := g.Server{Schema: schema, MaxUploadFiles: c.MaxUploadFiles, MaxUploadBytes: c.MaxUploadBytes, Batch: c.Batch, MaxBatchSize: c.MaxBatchSize, Persisted: store, Rebing: true, Headers: headers, Pretty: c.Pretty, EscapeHTML: c.EscapeHTML, QueryIDPrefix: c.QueryIDPrefix, CsrfGuard: c.CsrfGuard}
	p.servers[name] = server
	return server, nil
}

// Query executes a document directly against a named schema.
func (p *GraphQL) Query(ctx context.Context, name string, r g.Request) (g.Object, error) {
	server, err := p.Schema(name)
	if err != nil {
		return nil, err
	}
	return server.Schema.Execute(ctx, r), nil
}

// Register installs named and default routes with per-schema middleware.
func (p *GraphQL) Register(router *routing.Router) error {
	p.mu.Lock()
	configs := maps.Clone(p.config.Schemas)
	p.mu.Unlock()
	for name, c := range configs {
		server, err := p.Schema(name)
		if err != nil {
			return err
		}
		methods := c.Methods
		if len(methods) == 0 {
			methods = []string{"POST"}
		}
		for _, method := range methods {
			if method != "GET" && method != "POST" {
				return fmt.Errorf("invalid GraphQL method %q", method)
			}
		}
		var run Handler = server.Handle
		for i := len(c.Execution) - 1; i >= 0; i-- {
			run = c.Execution[i](run)
		}
		handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if c.Tracer != nil {
				ctx, span := c.Tracer.Start(req.Context(), "graphql."+name)
				defer span.End()
				req = req.WithContext(ctx)
			}
			result := run(req)
			var body bytes.Buffer
			enc := json.NewEncoder(&body)
			enc.SetEscapeHTML(c.EscapeHTML)
			if c.Pretty {
				enc.SetIndent("", "  ")
			}
			if enc.Encode(result) != nil {
				http.Error(w, "Internal server error", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			for k, v := range c.Headers {
				w.Header().Set(k, v)
			}
			if g.BadRequest(result) {
				w.WriteHeader(http.StatusBadRequest)
			}
			_, _ = w.Write(bytes.TrimSuffix(body.Bytes(), []byte("\n")))
		})
		path := "/" + strings.Trim(p.config.Prefix, "/")
		for _, method := range methods {
			registerHTTP(router, method, path+"/"+name, handler, c.RouteMiddleware)
			if name == p.config.Default {
				registerHTTP(router, method, path, handler, c.RouteMiddleware)
			}
		}
	}
	return nil
}

// Handle keeps the body available for GraphQL multipart and JSON decoding.
func registerHTTP(router *routing.Router, method, path string, handler http.Handler, layers []web.Middleware) {
	route := router.Handle(method+" "+path, handler)
	route.Middleware(layers...)
	route.Middleware(web.MiddlewareFunc(func(r *web.Request, _ web.Next) *web.Response {
		out := &bufferedResponse{response: web.Text("")}
		handler.ServeHTTP(out, withRequest(r))
		out.response.Body = out.Bytes()
		return out.response
	}))
}

type requestKey struct{}

func withRequest(r *web.Request) *http.Request {
	return r.Request.WithContext(context.WithValue(r.Context(), requestKey{}, r))
}

// RequestFrom returns the Laravel request and its authentication and routing state.
func RequestFrom(ctx context.Context) *web.Request {
	req, _ := ctx.Value(requestKey{}).(*web.Request)
	return req
}

// Complete GraphQL before the session and other route middleware unwind.
type bufferedResponse struct {
	bytes.Buffer
	response *web.Response
}

func (b *bufferedResponse) Header() http.Header    { return b.response.Header }
func (b *bufferedResponse) WriteHeader(status int) { b.response.Status = status }

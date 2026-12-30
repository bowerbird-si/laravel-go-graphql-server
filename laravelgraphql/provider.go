package laravelgraphql

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"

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
	SDL                string           `json:"sdl"`
	Methods            []string         `json:"method,omitempty"`
	Types              []string         `json:"types,omitempty"`
	Batch              bool             `json:"batch,omitempty"`
	Introspection      bool             `json:"introspection,omitempty"`
	Depth              int              `json:"query_max_depth,omitempty"`
	Complexity         int              `json:"query_max_complexity,omitempty"`
	Fields             map[string]Field `json:"-"`
	Queries, Mutations map[string]Field `json:"-"`
	RouteMiddleware    []web.Middleware `json:"-"`
	Execution          []Middleware     `json:"-"`
	Store              g.Store          `json:"-"`
	Options            g.Options        `json:"-"`
	Tracer             trace.Tracer     `json:"-"`
}

// Handler returns the serializable response of a single HTTP request.
type Handler func(*http.Request) any

// Middleware wraps the execution of a schema.
type Middleware func(Handler) Handler

// Check returns validation messages for public input paths.
type Check func(context.Context, g.Object) (map[string][]string, error)

// Field defines a query, mutation or object field resolver.
type Field struct {
	Signature          string
	Alias              string
	Aliases            map[string]string
	Privacy, Authorize func(context.Context, g.Field) bool
	Rules              []Check
	Messages           map[string]string
	Resolve            g.Resolver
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
		if f.Privacy != nil && !f.Privacy(ctx, info) {
			return nil, nil
		}
		if f.Authorize != nil && !f.Authorize(ctx, info) {
			return nil, g.ClientError{Message: "Unauthorized", Extensions: g.Object{"category": "authorization"}}
		}
		issues := map[string][]string{}
		for _, rule := range f.Rules {
			messages, err := rule(ctx, info.Arguments)
			if err != nil {
				return nil, err
			}
			for k, list := range messages {
				if msg := f.Messages[k]; msg != "" {
					list = []string{msg}
				}
				if len(list) > 0 {
					issues[k] = append(issues[k], list...)
				}
			}
		}
		if len(issues) > 0 {
			return nil, g.ClientError{Message: "validation", Extensions: g.Object{"category": "validation", "validation": issues}}
		}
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
}

// GraphQL owns a schema and type registry. Configure it before serving requests.
type GraphQL struct {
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

// Publish writes a starter configuration without replacing application files.
func Publish(path string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(file)
	enc.SetIndent("", "  ")
	err = enc.Encode(Config{Prefix: "graphql", Default: "default", Schemas: map[string]SchemaConfig{"default": {SDL: "type Query { hello: String }", Methods: []string{"POST"}}}})
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

// AddType registers an SDL definition and clears dependent schemas.
func (p *GraphQL) AddType(name, sdl string) { p.config.Types[name] = sdl; clear(p.servers) }

// Type looks up a registered type definition.
func (p *GraphQL) Type(name string) string { return p.config.Types[name] }

// ClearType removes a registered type.
func (p *GraphQL) ClearType(name string) { delete(p.config.Types, name); clear(p.servers) }

// AddSchema registers a schema configuration.
func (p *GraphQL) AddSchema(name string, c SchemaConfig) {
	p.config.Schemas[name] = c
	delete(p.servers, name)
}

// ClearSchema discards a cached instance.
func (p *GraphQL) ClearSchema(name string) { delete(p.servers, name) }

// Schema returns the cached executable server for a configured schema.
func (p *GraphQL) Schema(name string) (g.Server, error) {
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
	if c.Depth > 0 {
		opt.Depth = c.Depth
	}
	if c.Complexity > 0 {
		opt.Complexity = c.Complexity
	}
	opt.Resolvers = map[string]g.Resolver{}
	for k, v := range c.Options.Resolvers {
		opt.Resolvers[k] = v
	}
	for k, field := range c.Fields {
		opt.Resolvers[k] = field.Resolver()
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
			opt.Resolvers[root.name+"."+k] = f.Resolver()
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
	server := g.Server{Schema: schema, Batch: c.Batch, Persisted: c.Store, Rebing: true}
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
	for name, c := range p.config.Schemas {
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
		handler := func(r *web.Request) *web.Response {
			req := r.Request
			if c.Tracer != nil {
				ctx, span := c.Tracer.Start(req.Context(), "graphql."+name)
				defer span.End()
				req = req.WithContext(ctx)
			}
			return response(run(req))
		}
		path := "/" + strings.Trim(p.config.Prefix, "/")
		router.Match(methods, path+"/"+name, handler).Middleware(c.RouteMiddleware...)
		if name == p.config.Default {
			router.Match(methods, path, handler).Middleware(c.RouteMiddleware...)
		}
	}
	return nil
}

func response(result any) *web.Response {
	out := web.JSON(result)
	if g.BadRequest(result) {
		return out.WithStatus(http.StatusBadRequest)
	}
	return out
}

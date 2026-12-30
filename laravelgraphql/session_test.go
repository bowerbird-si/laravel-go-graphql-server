package laravelgraphql_test

import (
	"context"
	"fmt"
	g "github.com/bowerbird-si/laravel-go-graphql-server"
	lg "github.com/bowerbird-si/laravel-go-graphql-server/laravelgraphql"
	laravel "go.laravel.com"
	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/hash"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/routing"
	"go.laravel.com/web"
	"strings"
	"testing"
	"time"
)

type User struct {
	ID                    int64
	Name, Email, Password string
	RememberToken         *string
	CreatedAt, UpdatedAt  time.Time
}

func (u User) AuthIdentifier() string { return fmt.Sprint(u.ID) }
func (u User) AuthPassword() string   { return u.Password }
func (u User) AuthRememberToken() string {
	if u.RememberToken == nil {
		return ""
	}
	return *u.RememberToken
}
func createUsers(ctx context.Context) error {
	return db.From(ctx).Schema().Create(ctx, "users", func(t *db.Blueprint) {
		t.ID()
		t.String("name")
		t.String("email").Unique()
		t.String("password")
		t.RememberToken()
		t.Timestamps()
	})
}
func who(ctx context.Context) string {
	u := auth.User[User](ctx)
	if u == nil {
		return "guest"
	}
	return u.Name
}
func sessionAPI() *lg.GraphQL {
	p := lg.New(lg.Config{})
	req := lg.RequestFrom
	p.AddSchema("default", lg.SchemaConfig{
		Queries: map[string]lg.Field{
			"note": {Signature: ":String", Resolve: func(c context.Context, _ g.Field) (any, error) {
				if _, ok := c.Deadline(); !ok {
					return nil, fmt.Errorf("expected a deadline")
				}
				if err := c.Err(); err != nil {
					return nil, err
				}
				return fmt.Sprint(req(c).Session().Get("note")), nil
			}},
		},
		Mutations: map[string]lg.Field{
			"login": {Signature: ":String", Resolve: func(c context.Context, _ g.Field) (any, error) {
				if e := auth.Attempt(req(c), "a@example.test", "secret", true); e != nil {
					return nil, e
				}
				return "in", nil
			}},
			"logout": {Signature: ":String", Resolve: func(c context.Context, _ g.Field) (any, error) {
				if e := auth.Logout(req(c)); e != nil {
					return nil, e
				}
				return "out", nil
			}},
			"note": {Signature: ":String", Resolve: func(c context.Context, _ g.Field) (any, error) {
				req(c).Session().Put("note", "kept")
				return "put", nil
			}}},
		RouteMiddleware: []web.Middleware{web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
			ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
			defer cancel()
			return next(r.WithContext(ctx))
		})}})
	return p
}
func TestSession(t *testing.T) {
	for _, driver := range []string{"memory", "cookie"} {
		t.Run(driver, func(t *testing.T) {
			cfg := laraveltest.Config()
			cfg.Database.URL = "sqlite::memory:"
			cfg.Hashing.Rounds = hash.MinRounds
			cfg.Session.Driver = driver
			o := laravel.Options{Config: cfg, Drivers: []db.Driver{sqlite.Driver}, Migrations: []db.Migration{{Name: "0001_create_users_table", Run: createUsers}}, Middleware: func(m *laravel.Middleware, _ *config.Config) { m.Web.Append(auth.Session[User]{}) }, Routes: laravel.Routes{Web: func(r *routing.Router, _ *config.Config) {
				p := sessionAPI()
				if e := p.Register(r); e != nil {
					panic(e)
				}
				r.Get("/who", func(r *web.Request) *web.Response { return web.Text(who(r.Context())) })
			}}}
			c := laraveltest.New(t, o, laraveltest.RefreshDatabase)
			password, err := hash.Hasher{Rounds: hash.MinRounds}.Make("secret")
			if err != nil {
				t.Fatal(err)
			}
			u := User{Name: "ann", Email: "a@example.test", Password: password}
			if err := model.Create(c.Context(), &u); err != nil {
				t.Fatal(err)
			}
			query := func(q, want string) {
				t.Helper()
				res := c.PostJSON("/graphql", map[string]any{"query": q})
				if res.Status != 200 || !strings.Contains(res.Body, want) {
					t.Fatal(q, res.Status, res.Body)
				}
			}
			query("mutation{note}", `"note":"put"`)
			query("{note}", `"note":"kept"`)
			query("mutation{login}", `"login":"in"`)
			if res := c.Get("/who"); res.Body != "ann" {
				t.Fatal(res.Body)
			}
			query("mutation{logout}", `"logout":"out"`)
			if res := c.Get("/who"); res.Body != "guest" {
				t.Fatal(res.Body)
			}
		})
	}
}

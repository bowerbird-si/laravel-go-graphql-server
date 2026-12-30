// Package laravelgraphql registers GraphQLController routes in Laravel for Go.
package laravelgraphql

import (
	"context"
	"github.com/bowerbird-si/laravel-go-graphql-server"
	"github.com/vektah/gqlparser/v2/ast"
	"go.laravel.com/db"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// Routes registers POST /graphql for default and /graphql/name for other schemas.
func Routes(router *routing.Router, schemas map[string]graphqlserver.Server) {
	for name, server := range schemas {
		server.Schema = server.Schema.Introspection(false)
		path := "/graphql"
		if name != "" && name != "default" {
			path += "/" + name
		}
		router.Post(path, func(r *web.Request) *web.Response { return web.JSON(server.Handle(r.Request)) })
	}
}

// Guard runs authorization before validation, like Rebing Field::authorize.
func Guard(allow func(context.Context, graphqlserver.Field) bool, validate func(graphqlserver.Object) map[string][]string) func(graphqlserver.Resolver) graphqlserver.Resolver {
	return func(next graphqlserver.Resolver) graphqlserver.Resolver {
		return func(ctx context.Context, f graphqlserver.Field) (any, error) {
			if allow != nil && !allow(ctx, f) {
				return nil, graphqlserver.ClientError{Message: "Unauthorized", Extensions: graphqlserver.Object{"category": "authorization"}}
			}
			if validate != nil {
				if issues := validate(f.Arguments); len(issues) > 0 {
					return nil, graphqlserver.ClientError{Message: "validation", Extensions: graphqlserver.Object{"category": "validation", "validation": issues}}
				}
			}
			return next(ctx, f)
		}
	}
}

// Select applies an allowlist to immediate fields. Supply a required key column.
func Select(query *db.Query, f graphqlserver.Field, key string, allowed map[string]string) *db.Query {
	return query.Select(Columns(f, key, allowed)...)
}

// Columns returns the unique mapped names requested directly or through fragments.
func Columns(f graphqlserver.Field, key string, allowed map[string]string) []string {
	columns := []string{key}
	seen := map[string]bool{key: true}
	fragments := map[string]bool{}
	var walk func(ast.SelectionSet)
	walk = func(set ast.SelectionSet) {
		for _, item := range set {
			switch field := item.(type) {
			case *ast.Field:
				if col, ok := allowed[field.Name]; ok && !seen[col] {
					columns = append(columns, col)
					seen[col] = true
				}
			case *ast.InlineFragment:
				walk(field.SelectionSet)
			case *ast.FragmentSpread:
				if field.Definition != nil && !fragments[field.Name] {
					fragments[field.Name] = true
					walk(field.Definition.SelectionSet)
				}
			}
		}
	}
	walk(f.Selection)
	return columns

}

// PaginationType declares a length-aware pagination object.
func PaginationType(item string) graphqlserver.Definition {
	return graphqlserver.Definition{Name: item + "Pagination", Fields: []string{"data: [" + item + "!]!", "total: Int!", "per_page: Int!", "current_page: Int!", "from: Int", "to: Int", "last_page: Int!", "has_more_pages: Boolean!"}}
}

// SimplePaginationType omits the total and last page.
func SimplePaginationType(item string) graphqlserver.Definition {
	return graphqlserver.Definition{Name: item + "SimplePagination", Fields: []string{"data: [" + item + "!]!", "per_page: Int!", "current_page: Int!", "from: Int", "to: Int", "has_more_pages: Boolean!"}}
}

// CursorPaginationType supplies opaque next and previous cursors.
func CursorPaginationType(item string) graphqlserver.Definition {
	return graphqlserver.Definition{Name: item + "CursorPagination", Fields: []string{"data: [" + item + "!]!", "per_page: Int!", "previous_cursor: String", "next_cursor: String"}}
}

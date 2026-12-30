# Getting started

Run a query against a schema in memory, then register the same schema with the Laravel router.

Use Go 1.27 or later and Laravel 0.7. Install the package in your application.

```sh
go get github.com/bowerbird-si/laravel-go-graphql-server@v0.1.0
```

```go
package graphqlserver_test

import (
	"context"
	"fmt"
	graphql "github.com/bowerbird-si/laravel-go-graphql-server"
)

func Example() {
	schema, err := graphql.Build(graphql.Options{}, "", graphql.Definition{Name: "Query", Fields: []string{"greeting: String!"}})
	if err != nil {
		panic(err)
	}
	result := schema.Execute(context.Background(), graphql.Request{Query: "{ greeting }", Root: graphql.Object{"greeting": "Hello"}})
	fmt.Println(result["data"])
	// Output: map[greeting:Hello]
}
```

## Serve it on a route

`laravelgraphql.Routes` registers your schemas on the Laravel router. The key `default` serves POST at `/graphql`.

```go
package routes

import (
	"context"

	graphql "github.com/bowerbird-si/laravel-go-graphql-server"
	"github.com/bowerbird-si/laravel-go-graphql-server/laravelgraphql"
	"go.laravel.com/config"
	"go.laravel.com/routing"
)

func API(router *routing.Router, _ *config.Config) {
	schema, err := graphql.New(`type Query { greeting(name: String = "world"): String! }`, graphql.Options{
		Resolvers: map[string]graphql.Resolver{
			"Query.greeting": func(_ context.Context, field graphql.Field) (any, error) {
				name, _ := field.Arguments["name"].(string)
				return "Hello, " + name, nil
			},
		},
	})
	if err != nil {
		panic(err)
	}
	laravelgraphql.Routes(router, map[string]graphql.Server{"default": {Schema: schema}})
}
```

Send a JSON body with the content type `application/json`:

```json
{"query":"{ greeting(name: \"Ada\") }"}
```

The answer is `{"data":{"greeting":"Hello, Ada"}}`.

Read the [cookbook](cookbook.md) to add another schema or return a field error.

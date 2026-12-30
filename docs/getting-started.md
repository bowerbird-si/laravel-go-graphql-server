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

The example checks the greeting field. Register a map of servers through `laravelgraphql.Routes`. The key `default` serves POST at `/graphql`.
Send a JSON body with the query below and set the content type to `application/json`.

```json
{"query":"{ greeting }"}
```

Read the [cookbook](cookbook.md) to add another schema or return a field error.

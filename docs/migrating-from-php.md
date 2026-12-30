# Migrating from PHP

Map a PHP schema to a Go schema, then replay your client requests against both versions before switching traffic.

```php
$schema = GraphQL\Utils\BuildSchema::build('type Query { greeting: String! }');
$result = GraphQL\GraphQL::executeQuery($schema, '{ greeting }', ['greeting' => 'Hello']);
```

The [quick start](getting-started.md) performs the same operation in Go.

| PHP | Go |
| --- | --- |
| BuildSchema::build | New |
| GraphQL::executeQuery | Schema.Execute |
| SchemaPrinter::doPrint | Schema.SDL |
| GraphQLController | laravelgraphql.Routes |
| QueryDepth and QueryComplexity | Options.Depth and Options.Complexity |


## Move a Rebing query

This query returns a constant string. Replace the resolver body with the application lookup.

```php
use GraphQL\Type\Definition\Type;
use Rebing\GraphQL\Support\Query;

final class Greeting extends Query
{
    protected $attributes = ['name' => 'greeting'];

    public function type(): Type
    {
        return Type::nonNull(Type::string());
    }

    public function resolve(): string
    {
        return 'Hello';
    }
}
```

Use the package aliases below in the application's routes file.

```go
package routes

import (
    "context"
    g "github.com/bowerbird-si/laravel-go-graphql-server"
    "github.com/bowerbird-si/laravel-go-graphql-server/laravelgraphql"
    "go.laravel.com/routing"
)

func GraphQL(router *routing.Router) error {
    api := laravelgraphql.New(laravelgraphql.Config{})
    api.AddSchema("default", laravelgraphql.SchemaConfig{
        Queries: map[string]laravelgraphql.Field{
            "greeting": {
                Signature: ": String!",
                Resolve: func(context.Context, g.Field) (any, error) {
                    return "Hello", nil
                },
            },
        },
    })
    return api.Register(router)
}
```

POST `{"query":"{ greeting }"}` as JSON to `/graphql` or `/graphql/default`.
The response is `{"data":{"greeting":"Hello"}}`. Each additional schema gets
its own route, middleware and persisted query store.

## Bind application behavior

A privacy predicate returning false resolves to null. Authorization runs before
validation. Rules receive public input names. Apply a dotted alias such as
`users.*.email` to rename a nested key after validation. Message overrides are
indexed by input path. Return `__typename` on interface and union objects.
Keep request-specific authorization and data loaders out of the schema registry.

Go accepts up to ten multipart files in variables, list entries and input fields.

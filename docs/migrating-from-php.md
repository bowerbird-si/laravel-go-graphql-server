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

The ports use native resolvers and request limits. They do not run PHP service providers,
Artisan generators, tracing drivers or promise adapters. Use the framework router and
application middleware. Default validation covers executable documents, but messages,
suggestions, ordering and positions can differ for invalid requests. Schema printing
uses the native formatter. There is no subscription transport.

Use JSON objects for resolver results and return `__typename` on interface and union
values. Start with one schema and keep the default limits during migration.
Test your own custom scalar conversions, authorization errors and validation messages.

Use top-level variables for multipart uploads. Resolve list data in one application
call before returning it. Deferred promises do not cross requests.

# Cookbook

Connect a resolver to a field, protect it with an authorization check and expose the schema through a named route.

## Bind a field

Use Options.Resolvers with the key `Query.greeting`.
The [quick start](getting-started.md) shows the schema and the response. A field without
a resolver reads the matching key from its parent object. Aliases change the response key
and leave the resolver name unchanged.

## Check access before validation

Wrap a resolver with `laravelgraphql.Guard` and pass it authorization and validation callbacks.
Authorization errors have category `authorization`. Validation errors include the field
messages in `extensions.validation`. Use a private resolver error for database failures.

## Add a second schema

Register a map of servers through `laravelgraphql.Routes`. The key `default` serves POST at `/graphql`. For a second schema, use the name `catalog` and send the request to
`/graphql/catalog`. Give each schema its own resolver registry and cache.

## Read a page

Declare the pagination types using `laravelgraphql.PaginationType`.
Return `data`, `total`, `per_page`, `current_page`, `from`, `to`, `last_page` and
`has_more_pages` from the resolver. Clamp page size before asking the database for rows.

## Send a batch

Enable `Server.Batch` and POST a JSON array with up to ten requests.
The response array follows the input order. Authorize every operation individually.

## Choose database columns

Call `laravelgraphql.Select` with a Laravel database query, the resolver field,
a required primary key and a map from field names to approved database columns.
The helper follows fragments and removes duplicates. Aliases never become column names.

## Accept files

Declare `scalar Upload` in the schema. Send multipart fields named `operations`,
`map` and `0`. Set the variable to null and map part zero with
`{"0":["variables.file"]}`. Check the argument using a type assertion to `Upload`
and reject a missing file. The handler accepts paths such as `variables.files.0` and `variables.input.file`. It reads up
to ten files within the total body limit. Set `max_upload_bytes` and `max_upload_files` per schema. Use a smaller body
limit if your application accepts only small files.

## Validate a custom scalar

Use `Options.Literals` to check a literal in the document and `Options.Scalars` to
serialize a result. Return only client-safe reasons from the literal check. Validate
values supplied through variables in the resolver before doing any work.

## Batch related records

Collect the foreign keys for one page. Create a fresh `Deferred` lookup for each
request with those keys and a callback that loads the authorized rows. The first
lookup fetches all distinct keys together. If the client omits the related field,
the callback never runs. Missing keys resolve to null. Scope the lookup to one
user and selection, including any arguments that affect which rows may be read.
Attach the lookup function to each parent object and call it in the child resolver.

## Publish a configuration and generate declarations

Run these commands from your Laravel module root.

```sh
go run github.com/bowerbird-si/laravel-go-graphql-server/cmd/graphql publish graphql.json
go run github.com/bowerbird-si/laravel-go-graphql-server/cmd/graphql make:graphql:input Lookup --oneof
go run github.com/bowerbird-si/laravel-go-graphql-server/cmd/graphql make:graphql:query Greeting
```

Available generators are `type`, `input`, `enum`, `interface`, `union`, `scalar`,
`query`, `mutation`, `field`, `middleware`, `executionMiddleware` and `schemaConfig`.
Commands refuse to overwrite existing files. Edit the union members and resolver
bodies before registering the generated declarations. Import the generated graphql package in the application.

Load the JSON with `laravelgraphql.Load` and attach callbacks in code. The provider
registers POST by default. Add GET to a schema's method list for read-only queries.
Keep batching off unless your clients use it.

## Observe execution

Pass the application OpenTelemetry tracer in `SchemaConfig.Tracer` to emit operation and resolver spans.
Spans use schema and field names. They omit raw documents, variable values and
resolver results. Use the [migration guide](migrating-from-php.md) for a complete route.

## Schedule related fields

The execution queue collects deferred work across ready branches, including rows
in different lists. A resolver queues its key and returns a pending result. On the
first read, load all queued keys together and reuse the result for that request.
A mutation finishes each top-level field before starting the next one.

## Configure a schema

Use `headers` for constant response headers, `max_batch_size` for the batch ceiling,
and `execution_budget` to set the per-request work limit. Set a field's complexity
callback to account for a requested page size as well as the child selection.
Use the [security guide](security.md) when enabling GET, cookie authentication or
persisted operations.

## Route middleware

Use `r.PeekBody(n)` to inspect a bounded prefix in middleware. Leave the body
available to the GraphQL handler for JSON, form and multipart requests.
Laravel skips automatic input parsing on these routes. `ParseInput` and `Bind`
can succeed with empty input. Middleware receives a buffered response and can
inspect it before saving the session.

## Read the authenticated request

Use `laravelgraphql.RequestFrom(ctx)` from a route resolver or policy to access
the Laravel request, user and headers. Pass the original context to database calls
and pending work. Direct calls to `Schema.Execute` use the caller's context.
The schema options use zero for default limits. Set `escape_html` for escaped
HTML characters in JSON responses.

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
and reject a missing file. The handler supports top-level variables and reads up
to ten files within the total body limit. Use a separate route with a smaller body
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

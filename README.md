# laravel-go-graphql-server

<!-- kit:badges -->
[![CI](https://img.shields.io/github/actions/workflow/status/bowerbird-si/laravel-go-graphql-server/ci.yml?branch=main&style=flat&logo=githubactions&logoColor=white&label=CI)](https://github.com/bowerbird-si/laravel-go-graphql-server/actions/workflows/ci.yml) [![status: alpha](https://img.shields.io/badge/status-alpha-orange?style=flat)](#status-and-licence) [![Go reference](https://img.shields.io/badge/pkg.go.dev-reference-blue?style=flat&logo=go)](https://pkg.go.dev/github.com/bowerbird-si/laravel-go-graphql-server) [![docs](https://img.shields.io/badge/docs-guide-blue?style=flat&logo=readthedocs)](https://oss.bowerbird.si/go-graphql-server/) [![PHP parity: core](https://img.shields.io/badge/parity-core%20%C2%B7%2047%20fixtures-green?style=flat&logo=php)](#php-parity) [![Go 1.27](https://img.shields.io/badge/Go-1.27-blue?style=flat&logo=go)](#compatibility) [![Licence: MIT](https://img.shields.io/badge/licence-MIT-blue?style=flat)](LICENSE) [![Discord](https://img.shields.io/badge/community-Discord-5865F2?style=flat&logo=discord)](https://bowerbird.si/community)
<!-- /kit:badges -->

Go port of [`rebing/graphql-laravel`](https://github.com/rebing/graphql-laravel): build a GraphQL schema and serve queries and mutations in Laravel.

It aims to produce the same output as the PHP package on Laravel for Go, and is tested against fixtures
that PHP itself generates.

## Quick start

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

The same code is in [`example_test.go`](example_test.go); CI compiles it, and runs it when it has an `// Output:` line.

## PHP parity

<!-- kit:parity -->
Follows [rebing/graphql-laravel](https://github.com/rebing/graphql-laravel) 10.3.0 (commit `206ec9768b83`).

| Parity level | Abilities | Covered | Diverged | Planned | PHP fixtures | Last verified |
| --- | --- | --- | --- | --- | --- | --- |
| core | 398 | 369 | 29 | 0 | 47 | 2026-12-30 |

Every ability is listed in [`parity.toml`](https://github.com/bowerbird-si/laravel-go-graphql-server/blob/main/parity.toml), with the tests that cover it or the reason it differs.
<!-- /kit:parity -->

## Differences from PHP

The ports use a request-local promise queue and typed application callbacks.
PHP container injection, runtime reflection, global warning handlers and PHP event
loops have no direct equivalent. Configure routes, validation and tracing in the
application. GET always runs read-only. Go accepts up to ten multipart files in variables, list entries and input fields.
Batches share the validation, execution, introspection and complexity limits. Complexity callbacks
receive coerced arguments with defaults. Register resolvers on concrete objects
and policies on objects or interfaces. Lookahead counts expanded field and fragment visits.
Subscription operations execute once. Neither PHP package supplies a streaming transport.
Type loading and visibility run at schema construction. Typed visitors expose the
current scope. PHP stack getters, implementor-grouped lookahead output and exact AST source
locations after array conversion are unavailable. Supply field rules directly
instead of relying on PHP rule-prefix inference. Middleware implements the default
CSRF decision tree. Use framework middleware for custom switches. The HTTP API
uses native requests and responses instead of PSR factories. Cache expiry and
driver selection belong to the configured store factory.

A float outside the finite range produces a coercion error. Empty input objects
remain objects when a resolver encodes them as JSON. PHP can encode them as
empty arrays. Go preserves integer tokens in HTTP variables, including custom JSON values.

See the [migration guide](docs/migrating-from-php.md) for examples.

## Installation and configuration

See the [guide](https://github.com/bowerbird-si/laravel-go-graphql-server/blob/main/docs/index.md).

## Compatibility

<!-- kit:compatibility -->
| Module | Framework | Lowest supported | Latest tested | Go |
| --- | --- | --- | --- | --- |
| `github.com/bowerbird-si/laravel-go-graphql-server` | `go.laravel.com` v0.7.0 | v0.7.0 | v0.7.0 | 1.27 |
<!-- /kit:compatibility -->

<!-- kit:counts -->
59 tests · 47 PHP fixtures · 3 fuzz targets (counted by `kit readme`)
<!-- /kit:counts -->

<!-- kit:related -->
## Related packages

- [`laravel-rust-graphql-server`](https://github.com/bowerbird-si/laravel-rust-graphql-server): the Rust version of this package.
<!-- /kit:related -->

## Contributing

Issues and pull requests are welcome, of any size: bug reports, failing test cases, docs fixes, new
features. Contributions written with AI coding agents are welcome too; please say what you checked. Run
`scripts/kit ci` before opening a pull request, and see [CONTRIBUTING.md](CONTRIBUTING.md). If you aren't
sure, open an issue first.

## Credits

Based on [rebing/graphql-laravel](https://github.com/rebing/graphql-laravel). The core follows [webonyx/graphql-php](https://github.com/webonyx/graphql-php) 15.54.6. Both MIT notices are in [NOTICE](NOTICE).

## Status and licence

Maintenance status: active.

<!-- kit:licence -->
Licence: [MIT](LICENSE).
<!-- /kit:licence -->

Community package, not affiliated with Laravel.

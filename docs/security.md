# Security

Set transport limits before the framework buffers a request and authorize every field that can return private data.

## Default limits

| Resource | Ceiling |
| --- | ---: |
| HTTP body or GET parameters | 256 KiB |
| Query source | 64 KiB |
| Encoded variables | 64 KiB |
| Parser tokens | 4,096 |
| Name length | 256 bytes |
| Parser nesting and selection traversal | 48 |
| Field depth | 13 |
| Complexity per operation, one per expanded field | 500 |
| Field visits across the document | 1,000 |
| Aliases | 100 |
| Named spread visits | 128 |
| Selection work including repeated response keys | 4,096 |
| Resolver and list work | 10,000 units |
| Batch length when enabled | 10 |
| Validation work | 32,768 units |
| Document or execution errors | 100 |
| Variable errors | 50 plus the stop message |

Execution counts reachable fragment selections. Each repeated response key adds the
number of previous visits in its selection set to the work count. Each operation in a batch receives its own budget.
The core permits introspection. The default Laravel routes disable `__type` and `__schema`.
Debug output, batching and persisted queries start disabled.

## Application policy

Use trusted schema definitions. Apply timeouts, origin and CSRF checks, authentication and
per-user rate limits outside the executor. Bound resolver output and database page sizes.
Only expose messages that a client may read. Keep debug off outside local development.
Use a bounded, schema-specific cache with an expiry for automatic persisted queries.
A document hash identifies a document. Always check the current user's permissions.
Map selected names to known database columns and enforce permissions in the resolver.

Report concerns through the [security policy](../SECURITY.md).

Multipart requests have a separate 2 MiB body cap. Treat upload metadata as untrusted.
Check the file type and content before saving. Only accept files supplied by the
multipart parser through a type assertion to `Upload`.

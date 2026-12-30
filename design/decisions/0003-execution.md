# 0003. Request context and execution order

Accepted on 2026-12-30.

The Laravel adapter adds the framework request to its existing context and passes
it through field resolution. Applications retain the framework's user, request
values and cancellation. The executor processes ready fields on the calling
goroutine. A promise yields control to the request's shared queue.

One queue serves all list rows and object branches in an operation. Ready fields
run before the next deferred wave. Response keys keep document order. Top-level
mutations run serially. Policies are bound separately from resolver functions at
schema construction so the same checks cover implicit and deferred fields.

Laravel registers these paths through `Router.Handle`. Route middleware attaches
the current framework request before the HTTP handler reads the body. This leaves
one multipart decoder in charge of file mapping and keeps JSON integers intact.
Use route middleware that leaves the body unread. The last middleware runs the GraphQL
handler into a buffer and returns a normal Laravel response. Outer middleware
can inspect it and save session changes while the request context remains live.
Use `PeekBody` for inspection. Laravel skips automatic input parsing on these routes.

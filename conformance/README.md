# Conformance

The Rust repository owns the Composer project and cases for both ports.
Run `scripts/kit parity sync` to copy its pinned responses into
`testdata/conformance`. Run `go test ./...` to compare all JSON fields.

package graphqlserver

import (
	"context"
	"sync"
)

// Deferred returns a request-local lookup for a known set of related IDs.
// The first requested key triggers one fetch. Missing rows resolve to null.
// Create this inside a parent resolver and pass the lookup on its rows.
// Include authorization and tenant filtering in fetch.
func Deferred(ctx context.Context, keys []string, fetch func(context.Context, []string) (Object, error)) func(string) (any, error) {
	ids := make([]string, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		if !seen[key] {
			seen[key] = true
			ids = append(ids, key)
		}
	}
	load := sync.OnceValues(func() (Object, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return fetch(ctx, ids)
	})
	return func(key string) (any, error) {
		if !seen[key] {
			return nil, nil
		}
		rows, err := load()
		if err != nil {
			return nil, err
		}
		return rows[key], nil
	}
}

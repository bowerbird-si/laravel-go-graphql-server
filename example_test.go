package graphqlserver_test

import (
	"fmt"

	"github.com/bowerbird-si/laravel-go-graphql-server"
)

// The quick start: the README shows this example, and CI runs it.
func Example() {
	fmt.Println(graphqlserver.Version != "")
	// Output: true
}

// Command graphql publishes configuration or generates Laravel GraphQL declarations.
package main

import (
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/laravelgraphql"
	"os"
)

func main() {
	args := os.Args[1:]
	var err error
	switch {
	case len(args) == 2 && args[0] == "publish":
		err = laravelgraphql.Publish(args[1])
	case len(args) == 2 || len(args) == 3 && args[2] == "--oneof":
		_, err = laravelgraphql.Make("graphql", args[0], args[1], len(args) == 3)
	default:
		err = fmt.Errorf("usage: graphql publish PATH | graphql make:graphql:KIND NAME [--oneof]")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

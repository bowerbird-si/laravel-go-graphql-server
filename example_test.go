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

// Package scaffold writes GraphQL application declarations without loading the framework.
package scaffold

import (
	"encoding/json"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var identifier = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_]*$")

// Make writes a new Go declaration in package graphql, refusing to overwrite files.
func Make(dir, command, name string, oneOf bool) (string, error) {
	if !identifier.MatchString(name) {
		return "", fmt.Errorf("invalid declaration name %q", name)
	}
	kind := strings.TrimPrefix(command, "make:graphql:")
	if oneOf && kind != "input" {
		return "", fmt.Errorf("--oneof requires input")
	}
	text := "package graphql\n\n"
	var sdl string
	switch kind {
	case "enum":
		sdl = "enum " + name + " { ACTIVE INACTIVE }"
	case "type", "interface":
		sdl = kind + " " + name + " { id: ID! }"
	case "input":
		sdl = "input " + name
		if oneOf {
			sdl += " @oneOf"
		}
		sdl += " { id: ID label: String }"
	case "scalar":
		sdl = "scalar " + name
	case "union":
		sdl = "union " + name + " = First | Second"
	case "query", "mutation", "field":
		text += `import (
 "context"
 g "github.com/bowerbird-si/laravel-go-graphql-server"
 "github.com/bowerbird-si/laravel-go-graphql-server/laravelgraphql"
)
var ` + name + ` = laravelgraphql.Field{Signature: ": String",Resolve:func(ctx context.Context,field g.Field)(any,error){return nil,nil}}`
	case "executionMiddleware":
		text += `import (
 "net/http"
 "github.com/bowerbird-si/laravel-go-graphql-server/laravelgraphql"
)
func ` + name + `(next laravelgraphql.Handler)laravelgraphql.Handler{return func(r *http.Request)any{return next(r)}}`
	case "middleware":
		text += `import (
 "context"
 g "github.com/bowerbird-si/laravel-go-graphql-server"
)
func ` + name + `(next g.Resolver)g.Resolver{return func(ctx context.Context,f g.Field)(any,error){return next(ctx,f)}}`
	case "schemaConfig":
		text += `import "github.com/bowerbird-si/laravel-go-graphql-server/laravelgraphql"
var ` + name + `=laravelgraphql.SchemaConfig{Methods:[]string{"POST"},SDL:"type Query { hello: String }"}`
	default:
		return "", fmt.Errorf("unknown GraphQL command %q", command)
	}
	if sdl != "" {
		text += fmt.Sprintf("const %s = %q\n", name, sdl)
	}
	data, err := format.Source([]byte(text))
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	path := filepath.Join(dir, strings.ToLower(name)+".go")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return path, err
}

// Publish writes a starter configuration without replacing application files.
func Publish(path string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(file)
	enc.SetIndent("", "  ")
	err = enc.Encode(map[string]any{"prefix": "graphql", "default_schema": "default", "schemas": map[string]any{"default": map[string]any{"sdl": "type Query { hello: String }", "method": []string{"POST"}}}})
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

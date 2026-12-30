package graphqlserver

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestPHP(t *testing.T) {
	data, err := os.ReadFile("testdata/conformance/graphql.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			ID  string
			Out struct {
				Request struct {
					Schema, Query, OperationName string
					Variables, Root              Object
				}
				Response Object
			}
		}
	}
	if err = json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("empty fixtures")
	}
	for _, c := range fixture.Cases {
		t.Run(c.ID, func(t *testing.T) {
			r := c.Out.Request
			options := Options{}
			if c.ID == "authorization" {
				options.Resolvers = map[string]Resolver{"Query.restricted": func(context.Context, Field) (any, error) {
					return nil, ClientError{Message: "Unauthorized", Extensions: Object{"category": "authorization"}}
				}}
			}
			s, err := New(r.Schema, options)
			if err != nil {
				t.Fatal(err)
			}
			got := s.Execute(t.Context(), Request{Query: r.Query, OperationName: r.OperationName, Variables: r.Variables, Root: r.Root})
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var decoded Object
			if err = json.Unmarshal(raw, &decoded); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(decoded, c.Out.Response) {
				t.Errorf("got %s, want %v", raw, c.Out.Response)
			}
		})
	}
}

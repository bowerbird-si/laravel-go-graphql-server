package validation

import (
	"bufio"
	"encoding/json"
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/language"
	"github.com/bowerbird-si/laravel-go-graphql-server/types"
	"os"
	"reflect"
	"testing"
)

func TestDocumentRules(t *testing.T) {
	raw, err := os.ReadFile("../tests/reference/validator.graphql")
	if err != nil {
		t.Fatal(err)
	}
	s, err := types.BuildSchema(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	s.Scalars["Invalid"] = types.Scalar{ParseLiteral: func(n *language.Node) (any, error) {
		return nil, fmt.Errorf("Invalid scalar is always invalid: %s", n.Kind)
	}}
	in, err := os.Open("../tests/reference/validator.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	sc := bufio.NewScanner(in)
	count := 0
	for sc.Scan() {
		var v struct {
			Query    string
			Response []Error
		}
		if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		d, e := language.Parse(v.Query, language.Options{})
		var got []Error
		if e != nil {
			got = []Error{{Message: e.Message, Locations: []Location{{Line: e.Line, Column: e.Column}}}}
		} else {
			got = Validate(s, d, Options{})
		}
		if !reflect.DeepEqual(got, v.Response) {
			t.Fatalf("case %d got %v want %v", count, got, v.Response)
		}
		count++
	}
	if sc.Err() != nil || count != 380 {
		t.Fatalf("%d cases, %v", count, sc.Err())
	}
}
func TestRuleSelection(t *testing.T) {
	s, err := types.BuildSchema("type Query { next: Query value: Int }")
	if err != nil {
		t.Fatal(err)
	}
	d, e := language.Parse("{ missing value a:value }", language.Options{})
	if e != nil {
		t.Fatal(e)
	}
	got := Validate(s, d, Options{Rules: map[string]bool{"QueryComplexity": true}, Complexity: 2})
	if len(got) != 1 || got[0].Message != "Max query complexity should be 2 but got 3." {
		t.Fatal(got)
	}
}
func TestOptionalRules(t *testing.T) {
	s, err := types.BuildSchema("type Query { next: Query value: Int }")
	if err != nil {
		t.Fatal(err)
	}
	in, err := os.Open("../tests/reference/optional.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	sc := bufio.NewScanner(in)
	for sc.Scan() {
		var v struct {
			Query    string
			Response []Error
		}
		if err := json.Unmarshal(sc.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		d, e := language.Parse(v.Query, language.Options{})
		if e != nil {
			t.Fatal(e)
		}
		got := Validate(s, d, Options{Depth: 1, Complexity: 2, DisableIntrospection: true})
		if !reflect.DeepEqual(got, v.Response) {
			t.Fatalf("%s got %v want %v", v.Query, got, v.Response)
		}
	}
	if sc.Err() != nil {
		t.Fatal(sc.Err())
	}
}

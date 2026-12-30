package types

import (
	"encoding/json"
	"testing"
)

func TestSchemaRoundTrip(t *testing.T) {
	schema, err := BuildSchema("interface Named { name:String } type Book implements Named { name:String } type Query { books:[Named!]! }")
	if err != nil {
		t.Fatal(err)
	}
	extended, err := schema.Extend("extend type Book { price:Int }")
	if err != nil {
		t.Fatal(err)
	}
	if Find(schema.Types["Book"], "fields", "price") != nil {
		t.Fatal("original schema changed")
	}
	data, err := json.Marshal(extended.Introspection())
	if err != nil {
		t.Fatal(err)
	}
	client, err := BuildClientSchema(data)
	if err != nil {
		t.Fatal(err)
	}
	if client.Print(PrintOptions{}) != extended.Print(PrintOptions{}) {
		t.Fatal(client.Print(PrintOptions{}))
	}
	breaking, _ := extended.Changes(schema)
	if len(breaking) != 2 || breaking[1].Type != "FIELD_REMOVED" {
		t.Fatal(breaking)
	}
}
func TestSchemaRules(t *testing.T) {
	for _, s := range []string{"type Query { id:ID id:ID }", "type Query { a:Missing }", "type Query {x:Int} input A @oneOf {x:Int!}", "type Query {x:Int} union X = String", "type Query {x:Int} type X implements I {x:Int} interface I {y:Int}"} {
		if _, err := BuildSchema(s); err == nil {
			t.Fatal(s)
		}
	}
}

func TestContracts(t *testing.T) {
	for _, sdl := range []string{"input A{a:A!}", "input A{b:B!} input B{a:A!}", "interface Node{id:ID} type Book implements Node{id:String}", "interface Node{id(n:Int):ID} type Book implements Node{id:ID}", "type Book{id:ID} union Result=Book|Book"} {
		if _, err := BuildSchema("type Query {x:Int} " + sdl); err == nil {
			t.Fatal(sdl)
		}
	}
}

package graphqlserver

import "testing"

func TestRejectloneschemadefinition(t *testing.T) {
	if _, err := New("schema { query:Query } schema { query:Query } type Query {x:Int}", Options{}); err == nil {
		t.Fatal("expected a schema error")
	}
}

func TestRejectuniqueoperationtypes(t *testing.T) {
	if _, err := New("schema { query:Query query:Query } type Query {x:Int}", Options{}); err == nil {
		t.Fatal("expected a schema error")
	}
}

func TestRejectuniquetypenames(t *testing.T) {
	if _, err := New("type Query {x:Int} type Query {y:Int}", Options{}); err == nil {
		t.Fatal("expected a schema error")
	}
}

func TestRejectuniqueenumvaluenames(t *testing.T) {
	if _, err := New("type Query {x:Color} enum Color { RED RED }", Options{}); err == nil {
		t.Fatal("expected a schema error")
	}
}

func TestRejectuniquefielddefinitionnames(t *testing.T) {
	if _, err := New("type Query {x:Int x:String}", Options{}); err == nil {
		t.Fatal("expected a schema error")
	}
}

func TestRejectuniqueargumentdefinitionnames(t *testing.T) {
	if _, err := New("type Query {x(id:Int id:String):Int}", Options{}); err == nil {
		t.Fatal("expected a schema error")
	}
}

func TestRejectuniquedirectivenames(t *testing.T) {
	if _, err := New("directive @limit on FIELD directive @limit on FIELD type Query {x:Int}", Options{}); err == nil {
		t.Fatal("expected a schema error")
	}
}

func TestRejectpossibletypeextensions(t *testing.T) {
	if _, err := New("type Query {x:Int} extend type Missing { x:Int }", Options{}); err == nil {
		t.Fatal("expected a schema error")
	}
}

func TestRejectknownargumentnamesondirectives(t *testing.T) {
	if _, err := New("directive @tag on OBJECT type Query @tag(foo:1) { x:Int }", Options{}); err == nil {
		t.Fatal("expected a schema error")
	}
}

func TestRejectprovidedrequiredargumentsondirectives(t *testing.T) {
	if _, err := New("directive @tag(id:Int!) on OBJECT type Query @tag { x:Int }", Options{}); err == nil {
		t.Fatal("expected a schema error")
	}
}

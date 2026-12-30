package types

import (
	"github.com/bowerbird-si/laravel-go-graphql-server/language"
	"testing"
)

func TestCoercionStages(t *testing.T) {
	i, _ := Builtin("Int")
	if _, err := i.ParseValue("12"); err == nil || err.Error() != `Int cannot represent non-integer value: "12"` {
		t.Fatal(err)
	}
	if x, err := i.Serialize("12"); err != nil || x != 12 {
		t.Fatal(x, err)
	}
	if _, err := i.ParseValue(int64(2147483648)); err == nil || err.Error() != "Int cannot represent non 32-bit signed integer value: 2147483648" {
		t.Fatal(err)
	}
	literal, _ := language.ParseValue("-0", language.Options{})
	if _, err := i.ParseLiteral(literal); err == nil || err.Error() != "Int cannot represent non-integer value: -0" {
		t.Fatal(err)
	}
	b, _ := Builtin("Boolean")
	if x, err := b.Serialize("0"); err != nil || x != false {
		t.Fatal(x, err)
	}
	id, _ := Builtin("ID")
	if _, err := id.ParseValue(2.0); err == nil {
		t.Fatal("ID accepts integer and string inputs")
	}
}

package language

import (
	"strings"
	"testing"
)

func TestTokens(t *testing.T) {
	tokens, err := Lex("# café\r\n\"\\uD83C\\uDF75\" \"\\u{1f375}\"", 0)
	if err != nil || len(tokens) != 4 || tokens[0].Value != " café\r" || tokens[0].End != 6 || tokens[1].Start != 8 || tokens[1].Line != 2 || tokens[1].Value != "🍵" || tokens[2].Value != "🍵" {
		t.Fatal(tokens, err)
	}
	if _, err := Lex("1e+", 0); err == nil || err.Column != 4 || err.Message != "Syntax Error: Invalid number, expected digit but got: <EOF>" {
		t.Fatal(err)
	}
}
func TestVisitAndPrint(t *testing.T) {
	doc, err := Parse("{ a b { c } d }", Options{})
	if err != nil {
		t.Fatal(err)
	}
	Visit(doc, func(n *Node, leave bool) (*Node, Action) {
		if leave {
			return nil, Continue
		}
		if n.Kind == "Field" {
			switch n.Child("name").Value {
			case "d":
				return nil, Remove
			case "b":
				return nil, Skip
			}
		}
		if n.Kind == "Name" {
			n.Value = "z"
		}
		return nil, Continue
	})
	if got := Print(doc); got != "{\n  z\n  b {\n    c\n  }\n}\n" {
		t.Fatal(got)
	}
}
func TestSyntaxOptions(t *testing.T) {
	opt := Options{NoLocation: true, AllowLegacySDLEmptyFields: true, AllowLegacySDLImplementsInterfaces: true, ExperimentalFragmentVariables: true}
	for _, q := range []string{"fragment F($x:Int) on T{a(x:$x)}", "type A implements B C {}"} {
		doc, err := Parse(q, opt)
		if err != nil || doc.Loc != nil {
			t.Fatal(q, err)
		}
		if _, err = Parse(q, Options{}); err == nil {
			t.Fatal(q)
		}
	}
	if _, err := Parse("{x}", Options{MaxTokens: 2}); err == nil || err.Column != 3 {
		t.Fatal(err)
	}
	if _, err := ParseType(strings.Repeat("[", 80)+"String"+strings.Repeat("]", 80), Options{}); err == nil {
		t.Fatal("expected depth error")
	}
	v, err := ParseValue(`{x:["""hello""", $y]}`, Options{})
	if err != nil || Print(v) != `{ x: ["""hello""", $y] }` {
		t.Fatal(err, Print(v))
	}
}

func TestSourceAndFragments(t *testing.T) {
	src := NewSource("ä\r\n🍵", "")
	if line, col := src.Location(2); line != 1 || col != 3 {
		t.Fatal(line, col)
	}
	if line, col := src.Location(4); line != 2 || col != 2 {
		t.Fatal(line, col)
	}
	if _, err := Parse("{ ...F } fragment F on T { a { b } }", Options{RecursionLimit: 2, NoLocation: true}); err == nil || err.Column != 3 {
		t.Fatal(err)
	}
	if _, err := Lex("\"\\uD800\"", 0); err == nil || err.Column != 9 {
		t.Fatal(err)
	}
	if _, err := Lex("\xff", 0); err == nil || err.Message != "Syntax Error: Invalid UTF-8 byte: 0xFF" {
		t.Fatal(err)
	}
}

func FuzzParser(f *testing.F) {
	f.Add("query Example { ...F } fragment F on Query { x }")
	f.Add("type Query { x: Int }")
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 65536 {
			t.Skip()
		}
		if n, err := Parse(src, Options{}); err == nil {
			Print(n)
		}
	})
}

func TestDocumentNodes(t *testing.T) {
	source := `schema { query: Query }
extend schema { mutation: Write }
directive @tag(v: Int) repeatable on FIELD | SCALAR
scalar Date
extend scalar Date @tag
enum E { ONE }
extend enum E { TWO }
input Input { e: E }
extend input Input { n: Int }
interface Named { name: String }
extend interface Named { title: String }
"""A book"""
type Book implements Named { name: String }
extend type Book { title: String }
type Write { set: Int }
union Result = Book
extend union Result = Write
type Query { find(x: [Input!]!): Result }
query Find($e:E=ONE){ find(x:[{e:$e,n:1}]) @tag(v:2) { ...B ... on Book { title } } }
fragment B on Book { name(a:[true, null, 2.5, "ok", TWO]) }
`
	d, err := Parse(source, Options{})
	if err != nil {
		t.Fatal(err)
	}
	printed := Print(d)
	copy, err := Parse(printed, Options{})
	if err != nil || Print(copy) != printed {
		t.Fatal(err, printed)
	}
	for _, token := range []string{"extend schema", "extend scalar", "extend union", "extend enum", "extend input", "extend type", "extend interface", "2.5", "null", "...B", "@tag"} {
		if !strings.Contains(printed, token) {
			t.Fatal(printed)
		}
	}
}

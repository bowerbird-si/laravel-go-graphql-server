package graphqlserver

import (
	"bytes"
	"net/http/httptest"
	"testing"
)

func FuzzQuery(f *testing.F) {
	s, err := New("type Query { x: Int }", Options{})
	if err != nil {
		f.Fatal(err)
	}
	f.Add("{ x }")
	f.Add("{...A} fragment A on Query { ...A }")
	f.Fuzz(func(t *testing.T, q string) { s.Execute(t.Context(), Request{Query: q}) })
}
func FuzzHTTP(f *testing.F) {
	s, err := New("type Query { x: Int }", Options{})
	if err != nil {
		f.Fatal(err)
	}
	f.Add([]byte(`{"query":"{ x }"}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			t.Skip()
		}
		r := httptest.NewRequest("POST", "/graphql", bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		Server{Schema: s, Batch: true}.Handle(r)
	})
}

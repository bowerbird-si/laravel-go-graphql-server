package graphqlserver

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestLaravelTransport(t *testing.T) {
	schema, err := New("type Query {number:Int} type Mutation {set:Int}", Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := Server{Schema: schema, Batch: true, Rebing: true, Persisted: memoryStore{}, Root: Object{"number": 4, "set": 5}}
	ext := fmt.Sprintf(`"extensions":{"persistedQuery":{"version":1,"sha256Hash":"%x"}}`, sha256.Sum256([]byte("{number}")))
	requests := [][3]string{
		{"GET", "", "query=%7Bnumber%7D"}, {"GET", "", "query=mutation%7Bset%7D"},
		{"POST", "application/json", `{"query":"{number}"}`}, {"POST", "application/graphql", "{number}"},
		{"POST", "application/json", `[{"query":"{number}"},{"query":"{a:number}"}]`},
		{"POST", "application/json", `{"query":"{nope}"}`}, {"POST", "text/plain", "{number}"},
		{"POST", "application/json", "{" + ext + "}"}, {"POST", "application/json", `{"query":"{number}",` + ext + "}"}, {"POST", "application/json", "{" + ext + "}"},
	}
	in, err := os.Open("tests/reference/transport.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	sc := bufio.NewScanner(in)
	for i, c := range requests {
		if !sc.Scan() {
			t.Fatal(sc.Err())
		}
		uri := "/graphql"
		if c[0] == "GET" {
			uri += "?" + c[2]
		}
		r := httptest.NewRequest(c[0], uri, strings.NewReader(c[2]))
		r.Header.Set("Content-Type", c[1])
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var got, want any
		if err = json.Unmarshal(sc.Bytes(), &want); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(want, []any{float64(w.Code), got}) {
			t.Errorf("%d got %d %v want %v", i, w.Code, got, want)
		}
	}
}

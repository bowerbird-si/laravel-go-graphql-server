package graphqlserver

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

func TestExecutorInputs(t *testing.T) {
	file, err := os.Open("tests/reference/executor.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	sc := bufio.NewScanner(file)
	count := 0
	for sc.Scan() {
		var c struct {
			Query, Schema string
			Root          Object
			Result        json.RawMessage
		}
		if err = json.Unmarshal(sc.Bytes(), &c); err != nil {
			t.Fatal(err)
		}
		s, err := New(c.Schema, Options{})
		if err != nil {
			t.Fatal(err)
		}
		got := s.ExecuteJSON(t.Context(), Request{Query: c.Query, Root: c.Root})
		if string(got) != string(c.Result) {
			t.Fatalf("%s got %s want %s", c.Query, got, c.Result)
		}
		count++
	}
	if sc.Err() != nil || count != 32 {
		t.Fatal(count, sc.Err())
	}
}

package graphqlserver

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http/httptest"
	"testing"
)

func TestUpload(t *testing.T) {
	schema, err := New("scalar Upload type Query { ok: Boolean } type Mutation {save(file:Upload!):Int!}", Options{Resolvers: map[string]Resolver{"Mutation.save": func(_ context.Context, f Field) (any, error) {
		file, ok := f.Arguments["file"].(Upload)
		if !ok {
			return nil, ClientError{Message: "No multipart file"}
		}
		return len(file.Data), nil
	}}})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	if err = writer.WriteField("operations", `{"query":"mutation($file:Upload!){save(file:$file)}","variables":{"file":null}}`); err != nil {
		t.Fatal(err)
	}
	if err = writer.WriteField("map", `{"0":["variables.file"]}`); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("0", "sample.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write([]byte("tea")); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/graphql", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	Server{Schema: schema}.ServeHTTP(w, req)
	if w.Body.String() != "{\"data\":{\"save\":3}}\n" {
		t.Fatal(w.Body.String())
	}
}

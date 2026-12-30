// Port of StandardServer and rebing/graphql-laravel 10.3.0 (MIT).
package graphqlserver

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Store is a schema-specific cache of persisted queries. Set an expiry in Put.
type Store interface {
	Get(hash string) (string, bool)
	Put(hash, query string)
}

// Server implements GraphQL HTTP. Enable batches explicitly with Batch.
type Server struct {
	MaxUploadBytes                int64
	MaxUploadFiles                int
	Schema                        *Schema
	QueryIDPrefix                 string
	MaxBatchSize                  int
	Headers                       http.Header
	Pretty, EscapeHTML, CsrfGuard bool
	Batch                         bool
	Rebing                        bool
	Persisted                     Store
	Root                          Object
}

// ServeHTTP handles a bounded GraphQL request.
func (s Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != "GET" && r.Method != "POST" {
		w.Header().Set("Allow", "GET, POST")
		w.WriteHeader(405)
		return
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(s.EscapeHTML)
	if s.Pretty {
		enc.SetIndent("", "  ")
	}
	for k, values := range s.Headers {
		for _, v := range values {
			w.Header().Add(k, v)
		}
	}
	result := s.Handle(r)
	if BadRequest(result) {
		w.WriteHeader(http.StatusBadRequest)
	}
	_ = enc.Encode(result)
}

func apq(msg, code string) Object {
	return Object{"errors": []Object{{"message": msg, "extensions": struct {
		Code     string `json:"code"`
		Category string `json:"category"`
	}{code, "apq"}}}}
}
func (s Server) run(r *http.Request, req Request) any {
	req.Root = s.Root
	var register string
	if req.QueryID != "" {
		if s.Persisted == nil || s.QueryIDPrefix == "" {
			return failure("Persisted queries are not supported by this server")
		}
		if req.Query != "" {
			return failure("Only one of query and queryId may be provided.")
		}
		q, ok := s.Persisted.Get(s.QueryIDPrefix + req.QueryID)
		if !ok {
			return failure("PersistedQueryNotFound")
		}
		req.Query = q
	}
	if p, exists := req.Extensions["persistedQuery"]; exists {
		if s.Persisted == nil {
			return apq("PersistedQueryNotSupported", "PERSISTED_QUERY_NOT_SUPPORTED")
		}
		obj, _ := p.(Object)
		hash, _ := obj["sha256Hash"].(string)
		if len(hash) != 64 {
			return apq("provided sha does not match query", "INTERNAL_SERVER_ERROR")
		}
		if req.Query != "" {
			register = hash
		}
		if req.Query == "" {
			var ok bool
			req.Query, ok = s.Persisted.Get(hash)
			if !ok {
				return apq("PersistedQueryNotFound", "PERSISTED_QUERY_NOT_FOUND")
			}
		}
		if len(req.Query) > 65536 || fmt.Sprintf("%x", sha256.Sum256([]byte(req.Query))) != hash {
			return apq("provided sha does not match query", "INTERNAL_SERVER_ERROR")
		}

	}
	if req.Query == "" {
		return failure(`GraphQL Request must include at least one of those two parameters: "query" or "queryId"`)
	}
	req.http = true
	req.readOnly = r.Method == "GET"
	order := map[string][]string{}
	result := s.Schema.execute(r.Context(), req, order)
	if register != "" && result["errors"] == nil {
		s.Persisted.Put(register, req.Query)
	}
	return encodeResult(result, order)
}

const maxBody = 256 << 10

// Handle returns the JSON value to pass to Laravel's web.JSON.
func (s Server) Handle(r *http.Request) any {
	bad := failure("Invalid GraphQL request.")
	if s.CsrfGuard {
		if msg := CheckCSRF(r); msg != "" {
			return Object{"message": msg}
		}
	}
	media, _, mediaErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaErr != nil && r.Header.Get("Content-Type") != "" && r.Method != "GET" {
		return bad
	}
	if r.Method == "GET" || r.Method == "POST" && media == "application/x-www-form-urlencoded" {
		var rawQuery string
		if r.Method == "GET" {
			rawQuery = r.URL.RawQuery
		} else {
			if r.Body == nil {
				return bad
			}
			data, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
			if err != nil {
				return bad
			}
			rawQuery = string(data)
		}
		if len(rawQuery) > maxBody {
			return failure(limit)
		}
		q, err := url.ParseQuery(rawQuery)
		if err != nil {
			return bad
		}
		req := Request{QueryID: q.Get("queryId"), Query: q.Get("query"), OperationName: q.Get("operationName")}
		for key, dst := range map[string]*Object{"variables": &req.Variables, "extensions": &req.Extensions} {
			if raw := q.Get(key); raw != "" && !decode([]byte(raw), dst) {
				return bad
			}
		}
		return s.run(r, req)
	}
	if r.Method != "POST" || r.Body == nil {
		return bad
	}

	if media == "multipart/form-data" {
		return s.upload(r)
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(data) > maxBody {
		return failure(limit)
	}
	if media == "application/graphql" {
		return s.run(r, Request{Query: string(data)})
	}
	if media != "application/json" {
		if s.Rebing {
			return Object{"message": fmt.Sprintf("Could not decode request with content type: %q.", media)}
		}
		if media == "" {
			return failure(`Missing "Content-Type" header`)
		}
		return failure(fmt.Sprintf("Unexpected content type: %q", media))
	}
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '[' {
		var requests []Request
		if !decode(data, &requests) || len(requests) == 0 || len(requests) > 10 || s.MaxBatchSize != 0 && len(requests) > s.MaxBatchSize {
			return bad
		}
		out := make([]any, len(requests))
		b := &batchBudget{s.Schema.opt.ExecutionBudget, s.Schema.opt.IntrospectionBudget, s.Schema.opt.Complexity, 32768}
		for i, req := range requests {
			req.batch = b
			if !s.Batch {
				out[i] = failure("Batched queries are not supported by this server")
				if s.Rebing {
					out[i] = failure("Batch request received but batching is not supported")
				}
			} else {
				out[i] = s.run(r, req)
			}
		}
		return out
	}
	var req Request
	if !decode(data, &req) {
		return bad
	}
	return s.run(r, req)
}

func decode(data []byte, dst any) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	depth := 0
	for {
		t, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return false
		}
		if delim, ok := t.(json.Delim); ok {
			switch delim {
			case '[', '{':
				depth++
			case ']', '}':
				depth--
			}
			if depth > 48 {
				return false
			}
		}
	}
	d = json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return d.Decode(dst) == nil && d.Decode(new(any)) == io.EOF
}

// Upload is a multipart file in an Upload variable or nested input. Treat Name as untrusted.
type Upload struct {
	Name string
	Data []byte `json:"-"`
}

func (s Server) upload(r *http.Request) any {
	bad := failure("Invalid upload.")
	maxUpload, count := s.MaxUploadBytes, s.MaxUploadFiles
	if maxUpload == 0 {
		maxUpload = 2 << 20
	}
	if count == 0 {
		count = 10
	}
	if maxUpload < 1 || count < 1 || count > 10 {
		return bad
	}
	if r.ContentLength > maxUpload {
		return bad
	}
	if r.MultipartForm == nil {
		r.Body = http.MaxBytesReader(nil, r.Body, maxUpload)
		if err := r.ParseMultipartForm(maxUpload); err != nil {
			return bad
		}
		defer r.MultipartForm.RemoveAll()
	}
	form := r.MultipartForm
	if len(form.Value) != 2 || len(form.Value["operations"]) != 1 || len(form.Value["map"]) != 1 || len(form.File) > count {
		return bad
	}
	ops, rawMap := form.Value["operations"][0], form.Value["map"][0]
	var req Request
	var mapping map[string][]string
	if len(ops) > maxBody || len(rawMap) > 4096 || !decode([]byte(ops), &req) || !decode([]byte(rawMap), &mapping) {
		return bad
	}
	files := map[string]*Upload{}
	left := maxUpload - int64(len(ops)+len(rawMap))
	for key, headers := range form.File {
		if len(headers) != 1 || headers[0].Size > left {
			return bad
		}
		file, err := headers[0].Open()
		if err != nil {
			return bad
		}
		data, err := io.ReadAll(io.LimitReader(file, left+1))
		file.Close()
		left -= int64(len(data))
		if err != nil || left < 0 {
			return bad
		}
		files[key] = &Upload{headers[0].Filename, data}
	}
	if len(mapping) == 0 || len(mapping) > 10 || len(files) != len(mapping) {
		return bad
	}
	for key, paths := range mapping {
		if files[key] == nil || len(paths) == 0 {
			return bad
		}
		for _, path := range paths {
			keyPath, ok := strings.CutPrefix(path, "variables.")
			if !ok || !bindUpload(req.Variables, keyPath, *files[key]) {
				return bad
			}
		}
	}
	return s.run(r, req)
}

// BadRequest identifies a Laravel transport failure before GraphQL execution.
func BadRequest(result any) bool { obj, ok := result.(Object); return ok && obj["message"] != nil }

// CheckCSRF returns Rebing's default CsrfGuard rejection reason or an empty string.
func CheckCSRF(r *http.Request) string {
	if r.Method == "GET" {
		return "GET requests are not allowed by CSRF guard"
	}
	switch strings.ToLower(r.Header.Get("Sec-Fetch-Site")) {
	case "same-origin", "same-site":
		return ""
	case "cross-site", "none":
		return "Cross-site requests are not allowed"
	}
	if r.Header.Values("X-Requested-With") != nil {
		return ""
	}
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch media {
	case "", "multipart/form-data", "text/plain", "application/x-www-form-urlencoded":
		return "Request lacks indicators that it was not forged (no Sec-Fetch-Site, no custom header, simple Content-Type)"
	}
	return ""
}

func bindUpload(root Object, path string, file Upload) bool {
	var current any = root
	for {
		key, tail, more := strings.Cut(path, ".")
		if key == "" {
			return false
		}
		switch v := current.(type) {
		case Object:
			next, exists := v[key]
			if !exists {
				return false
			}
			if !more {
				if next != nil {
					return false
				}
				v[key] = file
				return true
			}
			current = next
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(v) || strconv.Itoa(i) != key {
				return false
			}
			if !more {
				if v[i] != nil {
					return false
				}
				v[i] = file
				return true
			}
			current = v[i]
		default:
			return false
		}
		path = tail
	}
}

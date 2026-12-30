package language

import "sort"

// Source indexes a UTF-8 document by Unicode code point and one-based line.
type Source struct {
	body, Name    string
	starts, bytes []int
}

// NewSource scans line terminators once. CRLF counts as one terminator.
func NewSource(body, name string) Source {
	if name == "" {
		name = "GraphQL request"
	}
	s := Source{body, name, []int{0}, []int{0}}
	i := 0
	for b, c := range body {
		if c == '\n' || c == '\r' && (b+1 == len(body) || body[b+1] != '\n') {
			s.starts = append(s.starts, i+1)
			s.bytes = append(s.bytes, b+1)
		}
		i++
	}
	return s
}

// Location returns the one-based line and column of a character offset.
func (s Source) Location(offset int) (int, int) {
	n := sort.Search(len(s.starts), func(i int) bool { return s.starts[i] > offset })
	if n == 0 {
		return 1, offset + 1
	}
	return n, offset - s.starts[n-1] + 1
}

// Line returns the one-based line without its terminator.
func (s Source) Line(n int) (string, bool) {
	if n < 1 || n > len(s.starts) {
		return "", false
	}
	body := s.body
	end := len(body)
	if n < len(s.starts) {
		end = s.bytes[n]
	}
	start := s.bytes[n-1]
	for end > start && (body[end-1] == '\n' || body[end-1] == '\r') {
		end--
	}
	return body[start:end], true
}

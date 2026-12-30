// Package types implements webonyx/graphql-php 15.54.6 type definitions (MIT).
package types

import (
	"encoding/json"
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/language"
	"math"
	"strconv"
	"strings"
)

// Scalar provides the three independent coercion hooks of a GraphQL scalar.
type Scalar struct {
	ParseValue   func(any) (any, error)
	Serialize    func(any) (any, error)
	ParseLiteral func(*language.Node) (any, error)
}

var scalarErrors = map[string]string{
	"Int":     "non-integer value",
	"Float":   "non numeric value",
	"String":  "a non string value",
	"Boolean": "a non boolean value",
	"ID":      "a non-string and non-integer value",
}

func phpFloat(f float64) string {
	s := strconv.FormatFloat(f, 'G', 14, 64)
	mantissa, exp, ok := strings.Cut(s, "E")
	if !ok {
		return s
	}
	if !strings.Contains(mantissa, ".") {
		mantissa += ".0"
	}
	return mantissa + "E" + exp[:1] + strings.TrimLeft(exp[1:], "0")
}

func safe(v any) string {
	switch x := v.(type) {
	case string:
		if x == "" {
			return "(empty string)"
		}
		return `"` + x + `"`
	case float64:
		return phpFloat(x)
	case json.Number:
		if f, err := x.Float64(); err == nil && strings.ContainsAny(x.String(), ".Ee") {
			return phpFloat(f)
		}
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func numeric(v any, output bool) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	case int32:
		return float64(x), true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		if output {
			s := strings.TrimSpace(x)
			if strings.ContainsAny(s, "xX_") {
				return 0, false
			}
			f, err := strconv.ParseFloat(s, 64)
			return f, err == nil
		}
	case bool:
		if output {
			if x {
				return 1, true
			}
			return 0, true
		}
	}
	return 0, false
}

func coerce(kind string, v any, output bool) (any, error) {
	why := scalarErrors[kind]
	switch kind {
	case "Int", "Float":
		f, ok := numeric(v, output)
		if ok && !math.IsNaN(f) && !math.IsInf(f, 0) {
			if kind == "Float" {
				return f, nil
			}
			if math.Trunc(f) == f {
				if f >= math.MinInt32 && f <= math.MaxInt32 {
					return int(f), nil
				}
				why = "non 32-bit signed integer value"
			}
		}
	case "String":
		if s, ok := v.(string); ok {
			return s, nil
		}
		if output {
			switch x := v.(type) {
			case nil:
				return "", nil
			case bool:
				if x {
					return "1", nil
				}
				return "", nil
			case int, int32, int64, float32, float64, json.Number:
				return safe(x), nil
			case fmt.Stringer:
				return x.String(), nil
			}
			why = "value"
		}
	case "ID":
		switch x := v.(type) {
		case string:
			return x, nil
		case int, int32, int64:
			return fmt.Sprint(x), nil
		case json.Number:
			if _, err := x.Int64(); err == nil {
				return x.String(), nil
			}
		case fmt.Stringer:
			if output {
				return x.String(), nil
			}
		}
	case "Boolean":
		if b, ok := v.(bool); ok {
			return b, nil
		}
		if output {
			switch x := v.(type) {
			case nil:
				return false, nil
			case string:
				return x != "" && x != "0", nil
			case []any:
				return len(x) > 0, nil
			case map[string]any:
				return len(x) > 0, nil
			}
			f, ok := numeric(v, false)
			return !ok || f != 0, nil
		}
	}
	return nil, fmt.Errorf("%s cannot represent %s: %s", kind, why, safe(v))
}

func literal(kind string, n *language.Node) (any, error) {
	switch kind {
	case "Int":
		if n.Kind == "IntValue" {
			if i, err := strconv.ParseInt(n.Value, 10, 32); err == nil && strconv.FormatInt(i, 10) == n.Value {
				return int(i), nil
			}
		}
	case "Float":
		if n.Kind == "FloatValue" || n.Kind == "IntValue" {
			if f, err := strconv.ParseFloat(n.Value, 64); err == nil {
				return f, nil
			}
		}
	case "Boolean":
		if n.Kind == "BooleanValue" {
			return n.Value == "true", nil
		}
	case "ID":
		if n.Kind == "StringValue" || n.Kind == "IntValue" {
			return n.Value, nil
		}
	case "String":
		if n.Kind == "StringValue" {
			return n.Value, nil
		}
	}
	return nil, fmt.Errorf("%s cannot represent %s: %s", kind, scalarErrors[kind], language.Print(n))
}

// Builtin returns the type's input, output and literal coercion functions.
func Builtin(name string) (Scalar, bool) {
	if _, ok := scalarErrors[name]; !ok {
		return Scalar{}, false
	}
	return Scalar{
		ParseValue:   func(v any) (any, error) { return coerce(name, v, false) },
		Serialize:    func(v any) (any, error) { return coerce(name, v, true) },
		ParseLiteral: func(n *language.Node) (any, error) { return literal(name, n) },
	}, true
}

// PrintSafe formats a variable for a public coercion diagnostic.
func PrintSafe(v any) string { return safe(v) }

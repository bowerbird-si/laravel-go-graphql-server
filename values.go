package graphqlserver

import (
	"encoding/json"
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/language"
	"github.com/bowerbird-si/laravel-go-graphql-server/types"
	"github.com/bowerbird-si/laravel-go-graphql-server/validation"
	"math"
	"sort"
	"strconv"
)

func raw(v *node, vars Object) any {
	if v == nil {
		return nil
	}
	switch v.Kind {
	case "NullValue":
		return nil
	case "Variable":
		return vars[name(v)]
	case "BooleanValue":
		return v.Value == "true"
	case "IntValue":
		i, _ := strconv.ParseInt(v.Value, 10, 64)
		return i
	case "FloatValue":
		f, _ := strconv.ParseFloat(v.Value, 64)
		return f
	case "ListValue":
		items := []any{}
		for _, it := range v.Children {
			items = append(items, raw(it, vars))
		}
		return items
	case "ObjectValue":
		obj := Object{}
		for _, it := range v.Children {
			obj[name(it)] = raw(it.Child("value"), vars)
		}
		return obj
	}
	return v.Value
}

type argumentError struct {
	at      *node
	message string
}

func (a argumentError) Error() string { return a.message }
func (e *execution) argument(n, a, v *node, depth int) (value any) {
	defer func() {
		if cause := recover(); cause != nil {
			if _, ok := cause.(argumentError); ok {
				msg := fmt.Sprintf("Argument %q has invalid value %s.", name(a), language.Print(v))
				if v.Kind == "Variable" {
					msg = fmt.Sprintf("Argument %q of non-null type %q must not be null.", name(a), language.Print(a.Child("type")))
				}
				if v.Kind == "Variable" {
					panic(argumentError{n, msg})
				}
				panic(argumentError{v, msg})
			}
			panic(cause)
		}
	}()
	return e.literal(a.Child("type"), v, depth)
}
func (e *execution) literal(t, v *node, depth int) any {
	e.remaining--
	if depth > 48 || e.remaining < 0 {
		panic(budgetError)
	}
	if v != nil && v.Kind == "Variable" && t != nil && t.Kind == "NonNullType" && e.vars[name(v)] == nil {
		panic(argumentError{at: v})
	}
	if v == nil || v.Kind == "NullValue" || v.Kind == "Variable" || t == nil {
		return raw(v, e.vars)
	}
	if t.Kind == "NonNullType" {
		t = t.Child("type")
	}
	if t.Kind == "ListType" {
		items := v.Children
		if v.Kind != "ListValue" {
			items = []*node{v}
		}
		out := []any{}
		for _, item := range items {
			out = append(out, e.literal(t.Child("type"), item, depth+1))
		}
		return out
	}
	if sc := e.s.schema.Scalars[name(t)]; sc.ParseLiteral != nil {
		a, err := sc.ParseLiteral(v)
		if i, ok := a.(int); ok && name(t) == "Int" {
			a = int64(i)
		}
		if err != nil {
			panic(err)
		}
		return a
	}
	if d := e.s.schema.Lookup(name(t)); d != nil && d.Value == "input" {
		return e.args(d, v, "fields", depth+1)
	}
	return raw(v, e.vars)
}
func (e *execution) args(def, n *node, role string, depth int) Object {
	obj := Object{}
	for _, a := range members(def, role) {
		k := name(a)
		v := find(n, role, k).Child("value")
		if v != nil && v.Kind == "Variable" {
			if _, ok := e.vars[name(v)]; !ok {
				v = nil
			}
		}
		if v == nil {
			v = a.Child("defaultValue")
		}
		if v != nil {
			obj[k] = e.argument(n, a, v, depth)
		}
	}
	return obj
}
func (e *execution) variables(op *node, vars Object) {
	for _, d := range members(op, "variableDefinitions") {
		if len(e.errors) >= 51 {
			return
		}
		k := name(d.Child("variable"))
		t := d.Child("type")
		v, ok := vars[k]
		if !ok && d.Child("defaultValue") != nil {
			e.vars[k] = e.literal(t, d.Child("defaultValue"), 0)
			continue
		}
		report := func(msg string) {
			if len(e.errors) == 50 {
				e.errors = append(e.errors, Object{"message": "Too many errors processing variables, error limit reached. Execution aborted."})
			} else if len(e.errors) < 50 {
				e.errors = append(e.errors, Object{"message": fmt.Sprintf("Variable \"$%s\" %s", k, msg), "locations": location(d)})
			}
		}
		if t.Kind == "NonNullType" && v == nil {
			if !ok {
				report(fmt.Sprintf("of required type %q was not provided.", language.Print(t)))
			} else {
				report(fmt.Sprintf("of non-null type %q must not be null.", language.Print(t)))
			}
			continue
		}
		if !ok {
			continue
		}
		e.vars[k] = e.input(t, v, "", 0, func(value any, path, msg string) {
			at := ""
			if path != "" {
				at = fmt.Sprintf(" at \"%s%s\"", k, path)
			}
			text := []rune(types.PrintSafe(value))
			if obj, ok := value.(Object); ok && len(obj) == 0 {
				text = []rune("[]")
			}
			if len(text) > 1000 {
				text = append(text[:997], '.', '.', '.')
			}
			report(fmt.Sprintf("got invalid value %s%s; %s", string(text), at, msg))
		})
	}
}
func (e *execution) input(t *node, v any, path string, depth int, report func(any, string, string)) any {
	e.remaining--
	if depth > 48 || e.remaining < 0 {
		panic(budgetError)
	}
	if len(e.errors) >= 51 {
		return nil
	}
	if v == nil {
		if t.Kind == "NonNullType" {
			report(v, path, fmt.Sprintf("Expected non-nullable type %q not to be null.", language.Print(t)))
		}
		return nil
	}
	if t.Kind == "NonNullType" {
		t = t.Child("type")
	}
	if t.Kind == "ListType" {
		items, ok := v.([]any)
		if obj, yes := v.(Object); yes {
			list := make([]any, len(obj))
			ok = true
			for i := range list {
				item, has := obj[strconv.Itoa(i)]
				if !has {
					ok = false
					break
				}
				list[i] = item
			}
			if ok {
				items = list
			}
		}
		if !ok {
			return []any{e.input(t.Child("type"), v, path, depth+1, report)}
		}
		if len(items) > e.remaining {
			panic(budgetError)
		}
		out := make([]any, len(items))
		for i, item := range items {
			out[i] = e.input(t.Child("type"), item, fmt.Sprintf("%s[%d]", path, i), depth+1, report)
		}
		return out
	}
	k := name(t)
	def := e.s.schema.Lookup(k)
	if def == nil {
		return nil
	}
	switch def.Value {
	case "input":
		obj, ok := v.(Object)
		if items, yes := v.([]any); yes && len(items) == 0 {
			obj = Object{}
			ok = true
		}
		if !ok {
			report(v, path, fmt.Sprintf("Expected type %q to be an object.", k))
			return nil
		}
		out := Object{}
		for _, f := range members(def, "fields") {
			key := name(f)
			typ := f.Child("type")
			if value, has := obj[key]; has {
				before := len(e.errors)
				item := e.input(typ, value, path+"."+key, depth+1, report)
				if before == len(e.errors) {
					out[key] = item
				}
			} else if d := f.Child("defaultValue"); d != nil {
				out[key] = e.literal(typ, d, depth+1)
			} else if typ.Kind == "NonNullType" {
				report(v, path, fmt.Sprintf("Field %q of required type %q was not provided.", key, language.Print(typ)))
			}
		}
		var unknown []string
		for key := range obj {
			if find(def, "fields", key) == nil {
				unknown = append(unknown, key)
			}
		}
		sort.Strings(unknown)
		for _, key := range unknown {
			if len(e.errors) >= 51 {
				break
			}
			report(v, path, fmt.Sprintf("Field %q is not defined by type %q.", key, k)+validation.Suggest(key, def, "fields", ""))
		}
		if find(def, "directives", "oneOf") != nil {
			if len(out) != 1 {
				report(v, path, fmt.Sprintf("OneOf input object %q must specify exactly one field.", k))
			} else {
				for field, item := range out {
					if item == nil {
						report(v, path, fmt.Sprintf("OneOf input object %q field %q must be non-null.", k, field))
					}
				}
			}
		}
		return out
	case "enum":
		str, ok := v.(string)
		if !ok {
			str = types.PrintSafe(v)
			report(v, path, fmt.Sprintf("Enum %q cannot represent non-string value: %s.", k, str)+validation.Suggest(str, def, "values", "the enum value "))
		} else if find(def, "values", str) == nil {
			report(v, path, fmt.Sprintf("Value %q does not exist in %q enum.", str, k)+validation.Suggest(str, def, "values", "the enum value "))
		}
		return v
	}
	if sc := e.s.schema.Scalars[k]; sc.ParseValue != nil {
		value, err := sc.ParseValue(normalize(k, v))
		if i, ok := value.(int); ok && k == "Int" {
			value = int64(i)
		}
		if err != nil {
			report(v, path, err.Error())
		}
		return value
	}
	return v
}
func normalize(k string, v any) any {
	if num, ok := v.(json.Number); ok {
		switch k {
		case "ID", "Int", "Float", "Boolean", "String":
			if i, err := num.Int64(); err == nil {
				return i
			}
			if f, err := num.Float64(); err == nil {
				return f
			}
		}
	}
	if f, ok := v.(float64); ok && k == "ID" && math.Trunc(f) == f && math.Abs(f) < 1<<53 {
		return int64(f)
	}
	return v
}

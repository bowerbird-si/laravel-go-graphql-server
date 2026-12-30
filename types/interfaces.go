package types

import (
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/language"
	"slices"
	"strings"
)

func (s *Schema) subtype(expected, actual *language.Node) bool {
	if actual.Kind == "NonNullType" && expected.Kind != "NonNullType" {
		return s.subtype(expected, actual.Child("type"))
	}
	if actual.Kind != expected.Kind {
		return false
	}
	if actual.Kind != "NamedType" {
		return s.subtype(expected.Child("type"), actual.Child("type"))
	}
	return Name(expected) == Name(actual) || slices.Contains(s.PossibleTypes(Name(expected)), Name(actual)) || Find(s.Types[Name(actual)], "interfaces", Name(expected)) != nil
}
func (s *Schema) contract(n, iface *language.Node) error {
	parent, child := Name(iface), Name(n)
	if parent == child {
		return fmt.Errorf("Type %s cannot implement itself because it would create a circular reference.", child)
	}
	for _, other := range Members(iface, "interfaces") {
		if Find(n, "interfaces", Name(other)) == nil {
			return fmt.Errorf("Type %s must implement %s because it is implemented by %s.", child, Name(other), parent)
		}
	}
	for _, f := range Members(iface, "fields") {
		k := Name(f)
		impl := Find(n, "fields", k)
		if impl == nil {
			return s.locate(fmt.Errorf("Interface field %s.%s expected but %s does not provide it.", parent, k, child), f, n)
		}
		a, b := f.Child("type"), impl.Child("type")
		if !s.subtype(a, b) {
			return s.locate(fmt.Errorf("Interface field %s.%s expects type %s but %s.%s is type %s.", parent, k, language.Print(a), child, k, language.Print(b)), a, b)
		}
		for _, arg := range Members(f, "arguments") {
			other := Find(impl, "arguments", Name(arg))
			if other == nil {
				return s.locate(fmt.Errorf("Interface field argument %s.%s(%s:) expected but %s.%s does not provide it.", parent, k, Name(arg), child, k), arg, impl)
			}
			at, bt := arg.Child("type"), other.Child("type")
			if language.Print(at) != language.Print(bt) {
				return s.locate(fmt.Errorf("Interface field argument %s.%s(%s:) expects type %s but %s.%s(%s:) is type %s.", parent, k, Name(arg), language.Print(at), child, k, Name(arg), language.Print(bt)), at, bt)
			}
		}
		for _, arg := range Members(impl, "arguments") {
			if required(arg) && Find(f, "arguments", Name(arg)) == nil {
				return s.locate(fmt.Errorf("Object field %s.%s includes required argument %s that is missing from the Interface field %s.%s.", child, k, Name(arg), parent, k), arg, f)
			}
		}
	}
	return nil
}
func (s *Schema) inputCycles() error {
	type entry struct {
		def    *language.Node
		fields []*language.Node
		index  int
	}
	done := map[string]bool{}
	for _, d := range s.Definitions {
		if d.Value != "input" || done[Name(d)] {
			continue
		}
		active := map[string]int{Name(d): 0}
		stack := []entry{{d, Members(d, "fields"), 0}}
		var path []*language.Node
		for len(stack) > 0 {
			frame := &stack[len(stack)-1]
			if frame.index == len(frame.fields) {
				done[Name(frame.def)] = true
				delete(active, Name(frame.def))
				stack = stack[:len(stack)-1]
				if len(path) > 0 {
					path = path[:len(path)-1]
				}
				continue
			}
			f := frame.fields[frame.index]
			frame.index++
			t := f.Child("type")
			if t.Kind != "NonNullType" || t.Child("type").Kind != "NamedType" {
				continue
			}
			k := Name(t)
			target := s.Types[k]
			if target == nil || target.Value != "input" || done[k] {
				continue
			}
			path = append(path, f)
			if i, ok := active[k]; ok {
				var keys []string
				for _, p := range path[i:] {
					keys = append(keys, Name(p))
				}
				return s.locate(fmt.Errorf("Cannot reference Input Object %q within itself through a series of non-null fields: %q.", k, strings.Join(keys, ".")), path[i:]...)
			}
			active[k] = len(path)
			stack = append(stack, entry{target, Members(target, "fields"), 0})
		}
	}
	return nil
}

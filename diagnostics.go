// Validation messages follow webonyx/graphql-php 15.54.6 (MIT).
package graphqlserver

import (
	"fmt"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"
	"github.com/vektah/gqlparser/v2/lexer"
	"strings"
)

// Index token starts once. PHP often reports both occurrences of a duplicate,
// or the name of a definition rather than its opening keyword.
type sourceIndex struct {
	tokens []lexer.Token
	starts map[gqlerror.Location]int
}

func indexSource(src *ast.Source) sourceIndex {
	idx := sourceIndex{starts: map[gqlerror.Location]int{}}
	l := lexer.New(src)
	for {
		t, err := l.ReadToken()
		if err != nil || t.Kind == lexer.EOF {
			break
		}
		if t.Kind == lexer.Comment {
			continue
		}
		idx.starts[gqlerror.Location{Line: t.Pos.Line, Column: t.Pos.Column}] = len(idx.tokens)
		idx.tokens = append(idx.tokens, t)
	}
	return idx
}
func (idx sourceIndex) at(i int) lexer.Token {
	if i < 0 || i >= len(idx.tokens) {
		return lexer.Token{}
	}
	return idx.tokens[i]
}
func (idx sourceIndex) loc(i int) gqlerror.Location {
	p := idx.at(i).Pos
	return gqlerror.Location{Line: p.Line, Column: p.Column}
}
func (idx sourceIndex) previous(i int, kind lexer.Type, value string) int {
	for j := i - 1; j >= 0; j-- {
		if idx.at(j).Kind == kind && (value == "" || idx.at(j).Value == value) {
			return j
		}
	}
	return i
}
func validationErrors(doc *ast.QueryDocument, errs gqlerror.List) Object {
	idx := indexSource(doc.Position.Src)
	out := []Object{}
	var unused, duplicates, inputs []Object
	duplicateVariables := map[string]bool{}
	for _, e := range errs {
		if len(out)+len(unused)+len(inputs)+len(duplicates) >= 100 {
			break
		}
		msg := e.Message
		loc := e.Locations
		if len(loc) > 0 {
			i := idx.starts[loc[0]]
			quoted := strings.Split(msg, `"`)
			one := func(n int) {
				if idx.at(n).Kind != lexer.Invalid {
					loc = []gqlerror.Location{idx.loc(n)}
				}
			}
			pair := func(a, b int) {
				if a >= 0 && b < len(idx.tokens) && a != b {
					loc = []gqlerror.Location{idx.loc(a), idx.loc(b)}
				}
			}
			switch {
			case strings.HasPrefix(msg, "There can be only one variable named "):
				msg = strings.Replace(msg, `"$`, `"`, 1)
				duplicateVariables[idx.at(i+1).Value] = true
				pair(idx.previous(i, lexer.Name, idx.at(i+1).Value), i+1)
			case strings.HasPrefix(msg, "Int cannot represent non-integer value: {"):
				if !strings.Contains(msg, `"`) {
					msg = strings.NewReplacer("{", "{ ", "}", " }", ":", ": ", ",", ", ").Replace(msg)
					msg = strings.Join(strings.Fields(msg), " ")
				}
			case strings.HasPrefix(msg, "Schema does not support operation type ") && len(quoted) > 1:
				msg = "Schema is not configured for " + quoted[1] + "s."
			case strings.HasPrefix(msg, "There can be only one operation named ") || strings.HasPrefix(msg, "There can be only one fragment named "):
				j := i + 1
				pair(idx.previous(j, lexer.Name, idx.at(j).Value), j)
			case strings.HasPrefix(msg, "There can be only one argument named ") || strings.HasPrefix(msg, "There can be only one input field named "):
				pair(idx.previous(i, lexer.Name, idx.at(i).Value), i)
			case strings.HasPrefix(msg, "Unknown directive "):
				one(i - 1)
			case strings.HasPrefix(msg, "The directive ") && strings.Contains(msg, "can only be used once"):
				msg = strings.Replace(msg, `"@`, `"`, 1)
				pair(idx.previous(i, lexer.Name, idx.at(i).Value)-1, i-1)
			case strings.HasPrefix(msg, "Unknown argument ") && len(quoted) > 3:
				parent, field, ok := strings.Cut(quoted[3], ".")
				if ok {
					msg = fmt.Sprintf("Unknown argument %q on field %q of type %q.", quoted[1], field, parent)
					for j := i + 1; j < len(idx.tokens) && idx.at(j).Kind != lexer.ParenR; j++ {
						if idx.at(j).Value == quoted[1] && idx.at(j+1).Kind == lexer.Colon {
							one(j)
							break
						}
					}
				}
			case strings.HasPrefix(msg, "Fragment cannot be spread here"):
				one(idx.previous(i, lexer.Spread, ""))
			case strings.HasPrefix(msg, "Fragment cannot condition on non composite type "):
				one(i + 1)
			case idx.at(i).Kind == lexer.Dollar && (strings.HasPrefix(msg, "Unknown type ") || strings.Contains(msg, "cannot be non-input type")):
				one(i + 3)
			case strings.Contains(msg, " is not defined") && strings.HasPrefix(msg, "Variable "):
				for _, op := range doc.Operations {
					if op.Position.Start <= idx.at(i).Pos.Start {
						loc = []gqlerror.Location{idx.loc(i), {Line: op.Position.Line, Column: op.Position.Column}}
					}
				}
			case strings.Contains(msg, " used in position expecting type "):
				for j := i - 1; j >= 0; j-- {
					if idx.at(j).Kind == lexer.Dollar && idx.at(j+1).Value == idx.at(i+1).Value && idx.at(j+2).Kind == lexer.Colon {
						pair(j, i)
						break
					}
				}
			case strings.HasPrefix(msg, "Fields ") && len(quoted) > 5 && strings.Contains(msg, "are different fields"):
				msg = fmt.Sprintf("Fields %q conflict because %s and %s are different fields. Use different aliases on the fields to fetch both if this was intentional.", quoted[1], quoted[3], quoted[5])
				pair(idx.previous(i, lexer.Name, quoted[1]), i)
			case strings.HasPrefix(msg, "Field ") && strings.Contains(msg, "must not have a selection") && len(quoted) > 3:
				msg = fmt.Sprintf("Field %q of type %q must not have a sub selection.", quoted[1], quoted[3])
				for j := i + 1; j < len(idx.tokens); j++ {
					if idx.at(j).Kind == lexer.BraceL {
						one(j)
						break
					}
				}
			case strings.HasPrefix(msg, "Field ") && strings.Contains(msg, "must have a selection") && len(quoted) > 3:
				msg = fmt.Sprintf("Field %q of type %q must have a sub selection.", quoted[1], quoted[3])
			case strings.HasPrefix(msg, "Cannot query field ") && len(quoted) > 3:
				switch quoted[3] {
				case "Int", "Float", "String", "ID", "Boolean":
					continue
				}
			case strings.HasPrefix(msg, "OneOf Input Object ") && len(quoted) > 1:
				count := 0
				depth := 0
				for j := i; j < len(idx.tokens); j++ {
					switch idx.at(j).Kind {
					case lexer.BraceL:
						depth++
					case lexer.BraceR:
						depth--
					case lexer.Colon:
						if depth == 1 {
							count++
						}
					}
					if depth == 0 {
						break
					}
				}
				msg = fmt.Sprintf("OneOf input object '%s' must specify exactly one field.", quoted[1])
				if count > 1 {
					msg = fmt.Sprintf("OneOf input object '%s' must specify exactly one field, but %d fields were provided.", quoted[1], count)
				}
			}
		}
		msg = strings.Replace(msg, "is required, but it was not provided.", "is required but not provided.", 1)
		item := Object{"message": msg}
		if len(loc) > 0 {
			item["locations"] = loc
		}
		if strings.HasPrefix(msg, "There can be only one variable named ") {
			duplicates = append(duplicates, item)
		} else if strings.HasPrefix(msg, "There can be only one input field named ") {
			inputs = append(inputs, item)
		} else if strings.Contains(msg, "is never used") {
			unused = append(unused, item)
		} else {
			out = append(out, item)
		}
	}
	out = append(duplicates, out...)
	out = append(out, inputs...)
	for _, item := range unused {
		parts := strings.Split(item["message"].(string), `"`)
		if len(parts) > 1 && strings.HasPrefix(parts[1], "$") && duplicateVariables[parts[1][1:]] {
			continue
		}
		out = append(out, item)
	}
	return Object{"errors": out}
}

// A subscription root cannot be conditional, even inside a fragment.
func subscriptionDirectives(doc *ast.QueryDocument) Object {
	for _, op := range doc.Operations {
		if op.Operation != ast.Subscription {
			continue
		}
		var locations []gqlerror.Location
		seen := map[string]bool{}
		var walk func(ast.SelectionSet)
		walk = func(set ast.SelectionSet) {
			for _, item := range set {
				switch field := item.(type) {
				case *ast.Field:
					for _, d := range field.Directives {
						if d.Name == "skip" || d.Name == "include" {
							locations = append(locations, gqlerror.Location{Line: d.Position.Line, Column: d.Position.Column - 1})
						}
					}
				case *ast.InlineFragment:
					walk(field.SelectionSet)
				case *ast.FragmentSpread:
					if !seen[field.Name] {
						seen[field.Name] = true
						if fragment := doc.Fragments.ForName(field.Name); fragment != nil {
							walk(fragment.SelectionSet)
						}
					}
				}
			}
		}
		walk(op.SelectionSet)
		if len(locations) > 0 {
			label := "Anonymous Subscription"
			if op.Name != "" {
				label = fmt.Sprintf("Subscription %q", op.Name)
			}
			return Object{"errors": []Object{{"message": label + " must not use `@skip` or `@include` directives in the top level selection.", "locations": locations}}}
		}
	}
	return nil
}

package types

import (
	"encoding/json"
	"fmt"
	"github.com/bowerbird-si/laravel-go-graphql-server/language"
	"strings"
)

type reflected struct {
	Name, Kind, Description, SpecifiedByURL                          string
	IsOneOf, IsDeprecated, IsRepeatable                              bool
	DefaultValue, DeprecationReason                                  *string
	OfType, Type                                                     *reflected
	InputFields, Fields, Args, Interfaces, PossibleTypes, EnumValues []reflected
	Locations                                                        []string
}

func (r reflected) typeText(depth int) (string, error) {
	if depth > 48 {
		return "", fmt.Errorf("Decorated type deeper than introspection query.")
	}
	if r.Kind != "LIST" && r.Kind != "NON_NULL" {
		return checkedName(r.Name)
	}
	if r.OfType == nil {
		return "", fmt.Errorf("Decorated type deeper than introspection query.")
	}
	child, err := r.OfType.typeText(depth + 1)
	if err != nil {
		return "", err
	}
	if r.Kind == "LIST" {
		return "[" + child + "]", nil
	}
	return child + "!", nil
}
func checkedName(s string) (string, error) {
	if len(s) == 0 || len(s) > 256 {
		return "", fmt.Errorf("Invalid GraphQL name.")
	}
	for i, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || i > 0 && c >= '0' && c <= '9') {
			return "", fmt.Errorf("Invalid GraphQL name.")
		}
	}
	return s, nil
}
func quoted(s string) string { return language.Print(&language.Node{Kind: "StringValue", Value: s}) }
func (r reflected) heading() string {
	if r.Description != "" {
		return quoted(r.Description) + " " + r.Name
	}
	return r.Name
}
func (r reflected) deprecation() string {
	if !r.IsDeprecated {
		return ""
	}
	if r.DeprecationReason == nil || *r.DeprecationReason == "No longer supported" {
		return " @deprecated"
	}
	return " @deprecated(reason:" + quoted(*r.DeprecationReason) + ")"
}
func arguments(args []reflected) (string, error) {
	if len(args) == 0 {
		return "", nil
	}
	items := []string{}
	for _, arg := range args {
		a, err := arg.field(true)
		if err != nil {
			return "", err
		}
		items = append(items, a)
	}
	return "(" + strings.Join(items, " ") + ")", nil
}
func (r reflected) field(input bool) (string, error) {
	if _, err := checkedName(r.Name); err != nil {
		return "", err
	}
	if r.Type == nil {
		return "", fmt.Errorf("Missing type for %s.", r.Name)
	}
	t, err := r.Type.typeText(0)
	if err != nil {
		return "", err
	}
	text := r.heading()
	if !input {
		a, err := arguments(r.Args)
		if err != nil {
			return "", err
		}
		text += a
	}
	text += ": " + t
	if input && r.DefaultValue != nil {
		v, e := language.ParseValue(*r.DefaultValue, language.Options{})
		if e != nil {
			return "", e
		}
		text += " = " + language.Print(v)
	}
	return text + r.deprecation(), nil
}
func references(items []reflected, sep string) (string, error) {
	var names []string
	for _, item := range items {
		if _, e := checkedName(item.Name); e != nil {
			return "", e
		}
		names = append(names, item.Name)
	}
	return strings.Join(names, sep), nil
}
func (r reflected) definition() (string, error) {
	if _, e := checkedName(r.Name); e != nil {
		return "", e
	}
	var keyword string
	for key, kind := range kinds {
		if kind == r.Kind {
			keyword = key
		}
	}
	if keyword == "" {
		return "", fmt.Errorf("Invalid or incomplete introspection result. Received type with unknown kind: %s.", r.Kind)
	}
	text := keyword + " " + r.Name
	if r.Description != "" {
		text = quoted(r.Description) + " " + text
	}
	if len(r.Interfaces) > 0 {
		names, e := references(r.Interfaces, " & ")
		if e != nil {
			return "", e
		}
		text += " implements " + names
	}
	if r.IsOneOf {
		text += " @oneOf"
	}
	if r.SpecifiedByURL != "" {
		text += " @specifiedBy(url:" + quoted(r.SpecifiedByURL) + ")"
	}
	if keyword == "union" {
		names, e := references(r.PossibleTypes, " | ")
		if e != nil {
			return "", e
		}
		return text + " = " + names, nil
	}
	if keyword == "scalar" {
		return text, nil
	}
	fields := r.Fields
	if keyword == "input" {
		fields = r.InputFields
	}
	items := []string{}
	for _, f := range fields {
		item, e := f.field(keyword == "input")
		if e != nil {
			return "", e
		}
		items = append(items, item)
	}
	for _, v := range r.EnumValues {
		if _, e := checkedName(v.Name); e != nil {
			return "", e
		}
		items = append(items, v.heading()+v.deprecation())
	}
	return text + " { " + strings.Join(items, " ") + " }", nil
}

// BuildClientSchema imports the data property of a full introspection response.
func BuildClientSchema(data []byte) (*Schema, error) {
	var result struct {
		Schema *struct {
			Description                               string
			QueryType, MutationType, SubscriptionType *reflected
			Types, Directives                         []reflected
		} `json:"__schema"`
	}
	if len(data) > 4<<20 || json.Unmarshal(data, &result) != nil || result.Schema == nil {
		return nil, fmt.Errorf("Invalid or incomplete introspection result.")
	}
	schema := result.Schema
	var parts []string
	roots := []string{}
	for i, t := range []*reflected{schema.QueryType, schema.MutationType, schema.SubscriptionType} {
		if t != nil {
			if _, e := checkedName(t.Name); e != nil {
				return nil, e
			}
			roots = append(roots, []string{"query", "mutation", "subscription"}[i]+": "+t.Name)
		}
	}
	if len(roots) > 0 {
		prefix := ""
		if schema.Description != "" {
			prefix = quoted(schema.Description) + " "
		}
		parts = append(parts, prefix+"schema { "+strings.Join(roots, " ")+" }")
	}
	for _, d := range schema.Directives {
		switch d.Name {
		case "include", "skip", "specifiedBy", "deprecated", "oneOf":
			continue
		}
		if _, e := checkedName(d.Name); e != nil {
			return nil, e
		}
		args, e := arguments(d.Args)
		if e != nil {
			return nil, e
		}
		text := "directive @" + d.Name + args
		if d.Description != "" {
			text = quoted(d.Description) + " " + text
		}
		if d.IsRepeatable {
			text += " repeatable"
		}
		for _, loc := range d.Locations {
			if _, e := checkedName(loc); e != nil {
				return nil, e
			}
		}
		parts = append(parts, text+" on "+strings.Join(d.Locations, " | "))
	}
	for _, t := range schema.Types {
		if _, builtin := scalarErrors[t.Name]; builtin || strings.HasPrefix(t.Name, "__") {
			continue
		}
		text, e := t.definition()
		if e != nil {
			return nil, e
		}
		parts = append(parts, text)
	}
	return BuildSchema(strings.Join(parts, "\n"))
}

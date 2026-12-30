package cli

import (
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/lealencar/lazydb/internal/catalog"
	"github.com/lealencar/lazydb/internal/errcode"
	"github.com/lealencar/lazydb/internal/rowdata"
)

const schemaDraft = "https://json-schema.org/draft/2020-12/schema"

type schema = jsonschema.Schema
type properties = map[string]*schema

// Infer from the actual encoder types, including embedded fields and omitempty.
// A builder belongs to one help request. Never publish a partial schema.
type schemaBuilder struct{ err error }

func (b *schemaBuilder) of(result any) *schema {
	s, err := jsonschema.ForType(reflect.TypeOf(result), nil)
	if err != nil {
		b.err = err
		return &schema{}
	}
	normalizeResult(s)
	return s
}

// The CLI initializes result slices even when empty. For optional pointers
// (scope, profile_index), omitempty removes nil rather than encoding null.
// Preserve nullable strings in positional rows, including row diffs.
func normalizeResult(s *schema) {
	if s.Items != nil {
		s.Type, s.Types = "array", nil
		normalizeResult(s.Items)
	}
	for name, p := range s.Properties {
		if !slices.Contains(s.Required, name) && len(p.Types) == 2 && slices.Contains(p.Types, "null") {
			for _, t := range p.Types {
				if t != "null" {
					p.Type, p.Types = t, nil
				}
			}
		}
		normalizeResult(p)
	}
}

func (b *schemaBuilder) schemaDiff() *schema {
	s := b.of(catalog.SchemaDiff{})
	if b.err != nil {
		return nil
	}
	change := s.Properties["changes"].Items
	// The catalog projects text, flags and ordered terms. Property names
	// depend on the kind of object and on the two database engines.
	for _, side := range []string{"before", "after"} {
		change.Properties[side].AdditionalProperties = &schema{
			Types: []string{"string", "boolean", "null", "array"},
			Items: &schema{Types: []string{"string", "boolean", "null"}},
		}
	}
	change.OneOf = []*schema{
		{Properties: properties{"change": constant("changed")}, Required: []string{"before", "after", "changed_fields"}},
		{Properties: properties{"change": constant("from_only"), "after": {Not: &schema{}}}, Required: []string{"before"}},
		{Properties: properties{"change": constant("to_only"), "before": {Not: &schema{}}}, Required: []string{"after"}},
	}
	return s
}

// CLI map envelopes have a fixed set of required keys. Add optional
// properties after constructing the object.
func object(fields properties) *schema {
	return &schema{
		Type: "object", Properties: fields, Required: slices.Sorted(maps.Keys(fields)),
		AdditionalProperties: &schema{Not: &schema{}},
	}
}

func constant(value any) *schema { return &schema{Const: &value} }

func rowsSchema(paged bool) *schema {
	s := object(properties{
		"columns":   {Type: "array", Items: &schema{Type: "string"}},
		"rows":      {Type: "array", Items: &schema{Type: "array", Items: &schema{Types: []string{"string", "null"}}}},
		"row_count": {Type: "integer", Minimum: new(0.0)},
		"truncated": {Type: "boolean"},
	})
	if paged {
		s.Properties["next_page_token"] = &schema{Type: "string", MinLength: new(1), Description: "Only for truncated pages"}
		s.DependentSchemas = properties{"next_page_token": {Properties: properties{"truncated": constant(true)}}}
		s.Properties["budget"] = &schema{Type: "integer", Minimum: new(1.0)}
		s.Properties["estimated_tokens"] = &schema{Type: "integer", Minimum: new(1.0)}
		s.Properties["limited_by"] = &schema{Type: "string", Enum: []any{"none", "rows", "budget"}}
		s.DependentRequired = map[string][]string{"estimated_tokens": {"budget"}, "limited_by": {"budget"}}
		s.DependentSchemas["budget"] = &schema{
			Required: []string{"estimated_tokens", "limited_by"},
			Not:      &schema{Required: []string{"next_page_token"}},
			If:       &schema{Properties: properties{"truncated": constant(false)}},
			Then:     &schema{Properties: properties{"limited_by": constant("none")}},
			Else:     &schema{Properties: properties{"limited_by": {Enum: []any{"rows", "budget"}}}},
		}
	}
	return s
}

// A statistic is a count, exact text (or null when there are no numbers),
// or a distribution. The selected metrics replace the defaults.
func (b *schemaBuilder) stats() *schema {
	s := b.of(rowdata.StatsResult{})
	if b.err != nil {
		return nil
	}
	metrics := object(properties{})
	metrics.MinProperties = new(1)
	for _, name := range statsMetrics {
		switch {
		case strings.HasSuffix(name, "_count"):
			metrics.Properties[name] = &schema{Type: "integer", Minimum: new(0.0)}
		case name == "distribution":
			metrics.Properties[name] = b.of(rowdata.Distribution{})
		default:
			metrics.Properties[name] = &schema{Types: []string{"string", "null"}}
		}
	}
	s.Properties["columns"].Items.Properties["metrics"] = metrics
	return s
}

// plan.Estimate carries raw engine JSON. SQLite has a recursive tree, while
// PostgreSQL preserves native operator-specific fields alongside Node Type.
func planSchema() *schema {
	node := object(properties{"id": {Type: "integer"}, "parent": {Type: "integer"}, "detail": {Type: "string"}})
	node.Properties["children"] = &schema{Type: "array", Items: &schema{Ref: "#/$defs/node"}}
	postgres := &schema{Type: "object", Required: []string{"Plan"}, Properties: properties{
		"Plan": {Type: "object", Required: []string{"Node Type"}, Properties: properties{"Node Type": {Type: "string", MinLength: new(1)}}},
	}}
	estimate := func(driver string, item, truncated *schema) *schema {
		return object(properties{
			"driver": constant(driver), "plan": {Type: "array", MinItems: new(1), Items: item}, "truncated": truncated,
		})
	}
	return &schema{Defs: properties{"node": node}, OneOf: []*schema{
		estimate("sqlite", &schema{Ref: "#/$defs/node"}, &schema{Type: "boolean"}),
		estimate("postgres", postgres, constant(false)),
	}}
}

func (b *schemaBuilder) doctor(ok bool) *schema {
	s := b.of(doctorReport{})
	if b.err != nil {
		return nil
	}
	s.Properties["ok"] = constant(ok)
	if ok {
		delete(s.Properties, "error")
	} else {
		s.Required = append(s.Required, "error")
		s.Properties["error"] = object(properties{"code": {Type: "string"}, "message": {Type: "string"}})
	}
	return s
}

func (b *schemaBuilder) errors(doctor bool) *schema {
	detail := object(properties{"message": {Type: "string"}, "code": {Type: "string"}, "action": {Type: "string"}})
	detail.Properties["sqlstate"] = &schema{Type: "string"}
	detail.Properties["position"] = &schema{Type: "integer", Minimum: new(1.0)}
	detail.Properties["line"] = &schema{Type: "integer", Minimum: new(1.0)}
	detail.Properties["column"] = &schema{Type: "integer", Minimum: new(1.0)}
	detail.Properties["category"] = &schema{Type: "string"}
	for _, category := range errcode.QueryCategories() {
		detail.Properties["category"].Enum = append(detail.Properties["category"].Enum, category)
	}
	detail.Properties["hint"] = &schema{Type: "string"}
	detail.Properties["retryable"] = constant(true)
	steps := make(map[string]bool)
	// Restrict each code to its registered action and retry policy.
	for _, code := range errcode.Codes() {
		for _, op := range []errcode.Operation{errcode.Other, errcode.Read, errcode.Export, errcode.Batch, errcode.Verification} {
			steps[code.Recovery(op).Next] = true
		}
		fields := code.Fields()
		choice := &schema{Properties: properties{"code": constant(code), "action": constant(fields["action"])}}
		if fields["retryable"] == true {
			choice.Required = []string{"retryable"}
		} else {
			choice.Properties["retryable"] = &schema{Not: &schema{}}
		}
		detail.OneOf = append(detail.OneOf, choice)
	}
	next := &schema{Type: "string", Description: "Manual guidance only. Never replay an uncertain export. A new read can return different rows."}
	for _, step := range slices.Sorted(maps.Keys(steps)) {
		next.Enum = append(next.Enum, step)
	}
	detail.Properties["recovery"] = object(properties{"next": next})
	s := object(properties{"error": detail})
	if doctor {
		s = &schema{OneOf: []*schema{s, b.doctor(false)}}
	}
	s.Schema = schemaDraft
	return s
}

package docparse

import (
	"slices"
	"strings"
)

// Reachable gives the Definitions that the Definition names in roots refer
// to, and the Definitions that those refer to in turn, by Definition name. Each
// has a copy of its schema, which the caller can change.
func (prog *Program) Reachable(roots map[string]struct{}) map[string]Reference {
	defs := prog.Definitions()
	out := make(map[string]Reference)
	var queue []string
	for name := range roots {
		queue = append(queue, name)
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if _, done := out[name]; done {
			continue
		}
		ref, ok := defs[name]
		if !ok {
			continue
		}
		ref.Schema = ref.Schema.Copy()
		out[name] = ref
		ref.Schema.walkReferences(func(r string) { queue = append(queue, r) })
	}
	return out
}

func (s *Schema) walkReferences(visit func(string)) {
	if s == nil {
		return
	}
	if s.Reference != "" {
		visit(s.Reference)
	}
	s.Items.walkReferences(visit)
	s.AdditionalProperties.walkReferences(visit)
	for _, p := range s.Properties {
		p.walkReferences(visit)
	}
	for _, alt := range s.OneOf {
		alt.walkReferences(visit)
	}
	for _, alt := range s.AnyOf {
		alt.walkReferences(visit)
	}
}

// trimReferencePrefixes turns each $ref in s, which a schema file can write as
// "#/definitions/T" or "#/components/schemas/T", into the Definition name T.
func (s *Schema) trimReferencePrefixes() {
	if s == nil {
		return
	}
	for _, prefix := range []string{"#/definitions/", "#/components/schemas/"} {
		s.Reference = strings.TrimPrefix(s.Reference, prefix)
	}
	s.Items.trimReferencePrefixes()
	s.AdditionalProperties.trimReferencePrefixes()
	for _, p := range s.Properties {
		p.trimReferencePrefixes()
	}
	for _, alt := range s.OneOf {
		alt.trimReferencePrefixes()
	}
	for _, alt := range s.AnyOf {
		alt.trimReferencePrefixes()
	}
}

// Copy gives a deep copy of s.
func (s *Schema) Copy() *Schema {
	if s == nil {
		return nil
	}
	c := *s
	c.Enum = slices.Clone(s.Enum)
	c.Required = slices.Clone(s.Required)
	c.FieldWhitelist = slices.Clone(s.FieldWhitelist)
	c.Readonly = copyBool(s.Readonly)
	c.Nullable = copyBool(s.Nullable)
	c.XNullable = copyBool(s.XNullable)
	c.Items = s.Items.Copy()
	c.AdditionalProperties = s.AdditionalProperties.Copy()
	if s.Properties != nil {
		c.Properties = make(map[string]*Schema, len(s.Properties))
		for k, p := range s.Properties {
			c.Properties[k] = p.Copy()
		}
	}
	c.OneOf = copySchemas(s.OneOf)
	c.AnyOf = copySchemas(s.AnyOf)
	return &c
}

func copySchemas(ss []*Schema) []*Schema {
	if ss == nil {
		return nil
	}
	out := make([]*Schema, len(ss))
	for i, s := range ss {
		out[i] = s.Copy()
	}
	return out
}

func copyBool(b *bool) *bool {
	if b == nil {
		return nil
	}
	v := *b
	return &v
}

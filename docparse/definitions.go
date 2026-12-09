package docparse

import (
	"slices"
	"strings"
)

// Reachable gives the Definitions that the Definition names in roots refer
// to, and the Definitions that those refer to in turn, by Definition name. Each
// has a copy of its schema, without its {omitdoc} properties, which the caller
// can change.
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
		ref.Schema.Walk(func(s *Schema) {
			for k, p := range s.Properties {
				if p.OmitDoc {
					delete(s.Properties, k)
				}
			}
			if s.Reference != "" {
				queue = append(queue, s.Reference)
			}
		})
	}
	return out
}

// Walk calls visit for s and then for each schema inside it: its items,
// additional properties, properties and alternatives. visit can change the
// schema it gets, and Walk then goes into what visit left.
func (s *Schema) Walk(visit func(*Schema)) {
	if s == nil {
		return
	}
	visit(s)
	s.Items.Walk(visit)
	s.AdditionalProperties.Walk(visit)
	for _, p := range s.Properties {
		p.Walk(visit)
	}
	for _, alt := range s.OneOf {
		alt.Walk(visit)
	}
	for _, alt := range s.AnyOf {
		alt.Walk(visit)
	}
}

// trimReferencePrefixes turns each $ref in s, which a schema file can write as
// "#/definitions/T" or "#/components/schemas/T", into the Definition name T.
func (s *Schema) trimReferencePrefixes() {
	s.Walk(func(s *Schema) {
		for _, prefix := range []string{"#/definitions/", "#/components/schemas/"} {
			s.Reference = strings.TrimPrefix(s.Reference, prefix)
		}
	})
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

// reset forgets the Endpoints, References and parsed files of an earlier scan.
// It keeps the References that the default responses reach, since kconfig
// resolves those before the first scan.
func (prog *Program) reset() {
	prog.Endpoints = nil
	roots := map[string]struct{}{}
	for _, r := range prog.Config.DefaultResponse {
		if r.Body != nil {
			roots[r.Body.Reference] = struct{}{}
		}
	}
	keep := prog.Reachable(roots)
	for k := range prog.references {
		if _, ok := keep[k]; !ok {
			delete(prog.references, k)
			delete(prog.jsonKeys, k)
		}
	}
	prog.types = newTypeSource()
}

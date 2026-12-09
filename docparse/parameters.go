package docparse

import (
	"fmt"
	"slices"
	"sort"

	"github.com/teamwork/utils/v2/goutil"
)

// Parameter is one field of a path, query or form Directive.
type Parameter struct {
	Name     string
	Required bool
	Schema   *Schema // A copy, which the caller can change.
}

// Parameters gives the Parameters of the path, query or form Directive r.
//
// Path Parameters come in name order and are all required; {omitdoc} only
// drops their description, since a path can not leave one out. Query and form
// Parameters come in field order, without a field that is tagged "-" or
// {omitdoc}.
func (prog *Program) Parameters(r *Ref) ([]Parameter, error) {
	ref, ok := prog.references[r.Reference]
	if !ok || ref.Schema == nil {
		return nil, fmt.Errorf("no schema for %q", r.Reference)
	}

	if ref.Context == "path" {
		names := make([]string, 0, len(ref.Schema.Properties))
		for name := range ref.Schema.Properties {
			names = append(names, name)
		}
		sort.Strings(names)

		params := make([]Parameter, 0, len(names))
		for _, name := range names {
			s := ref.Schema.Properties[name].Copy()
			if s.OmitDoc {
				s.Description = ""
			}
			params = append(params, Parameter{Name: name, Required: true, Schema: s})
		}
		return params, nil
	}

	var params []Parameter
	for _, f := range ref.Fields {
		name := goutil.TagName(f.KindField, ref.Context)
		if name == "-" {
			continue
		}
		s := ref.Schema.Properties[name]
		if s == nil {
			return nil, fmt.Errorf("schema is nil for %s field %q in %q",
				ref.Context, name, r.Reference)
		}
		if s.OmitDoc {
			continue
		}
		params = append(params, Parameter{
			Name:     name,
			Required: slices.Contains(ref.Schema.Required, name),
			Schema:   s.Copy(),
		})
	}
	return params, nil
}

package docparse

import (
	"go/build"
	"reflect"
	"sort"
	"testing"
)

// TestReferenceIdentity covers how getReference keys a Reference: by package,
// type name and Location, numbered when two share a base name. Files g and h
// import repa/report and repb/report, which both declare a type Nested, so
// both files look up "report.Nested".
func TestReferenceIdentity(t *testing.T) {
	const (
		g = "./testdata/src/g/g.go"
		h = "./testdata/src/h/h.go"
	)
	type use struct {
		context string
		top     bool
		lookup  string
		file    string

		wantKey   string
		wantPkg   string
		wantShape bodyShape
	}
	tests := []struct {
		name     string
		uses     []use
		wantDefs []string
	}{
		{"same type twice", []use{
			{"req", true, "report.Nested", g, "report.Nested", "repa/report", bodyShape{}},
			{"req", true, "report.Nested", g, "report.Nested", "repa/report", bodyShape{}},
		}, []string{"report.Nested"}},

		{"request and response body share a Location", []use{
			{"req", true, "report.Nested", g, "report.Nested", "repa/report", bodyShape{}},
			{"resp", true, "report.Nested", g, "report.Nested", "repa/report", bodyShape{}},
		}, []string{"report.Nested"}},

		{"two packages with one base name", []use{
			{"req", true, "report.Nested", g, "report.Nested", "repa/report", bodyShape{}},
			{"resp", true, "report.Nested", h, "report.Nested2", "repb/report", bodyShape{}},
			{"req", true, "report.Nested", g, "report.Nested", "repa/report", bodyShape{}},
		}, []string{"report.Nested", "report.Nested2"}},

		{"nested in a parameter and in a body", []use{
			{"query", false, "report.Nested", g, "report.Nested", "repa/report", bodyShape{}},
			{"resp", false, "report.Nested", g, "report.Nested2", "repa/report", bodyShape{}},
		}, []string{"report.Nested", "report.Nested2"}},

		{"a parameter Directive is not a Definition", []use{
			{"query", true, "report.Nested", g, "query:report.Nested", "repa/report", bodyShape{}},
			{"resp", true, "report.Nested", g, "report.Nested", "repa/report", bodyShape{}},
		}, []string{"report.Nested"}},

		{"two packages in one parameter Location", []use{
			{"path", true, "report.Nested", g, "path:report.Nested", "repa/report", bodyShape{}},
			{"path", true, "report.Nested", h, "path:report.Nested2", "repb/report", bodyShape{}},
		}, []string{}},

		{"a slice keeps the Definition of its type", []use{
			{"resp", true, "[]report.Nested", g, "report.Nested", "repa/report", bodyShape{isSlice: true}},
			{"resp", true, "report.Nested", g, "report.Nested", "repa/report", bodyShape{}},
		}, []string{"report.Nested"}},

		{"a wrapper keeps the Definition of its type", []use{
			{"resp", true, "[data:report.Nested]", g, "report.Nested", "repa/report", bodyShape{wrapper: "data"}},
		}, []string{"report.Nested"}},

		{"a named slice type", []use{
			{"req", true, "example.com/m.Items", "./testdata/src/a/a.go", "m.Item", "example.com/m", bodyShape{isSlice: true}},
		}, []string{"m.Item"}},
	}

	orig := build.Default.GOPATH
	build.Default.GOPATH = "./testdata"
	defer func() { build.Default.GOPATH = orig }()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prog := NewProgram(false)
			for i, u := range tt.uses {
				ref, shape, err := getReference(prog, u.context, u.top, false, u.lookup, u.file)
				if err != nil {
					t.Fatalf("use %d: %v", i, err)
				}
				if ref.Lookup != u.wantKey || ref.Package != u.wantPkg || shape != u.wantShape {
					t.Errorf("use %d: got key %q, package %q, shape %+v; want %q, %q, %+v",
						i, ref.Lookup, ref.Package, shape, u.wantKey, u.wantPkg, u.wantShape)
				}
				if stored, ok := prog.Reference(ref.Lookup); !ok || stored.Package != u.wantPkg {
					t.Errorf("use %d: Reference(%q) = %+v, %v; want package %q",
						i, ref.Lookup, stored, ok, u.wantPkg)
				}
			}

			defs := []string{}
			for name, ref := range prog.Definitions() {
				defs = append(defs, name)
				if ref.Schema == nil || ref.Schema.Type != "object" {
					t.Errorf("Definition %q has schema %+v, want an object", name, ref.Schema)
				}
			}
			sort.Strings(defs)
			if !reflect.DeepEqual(defs, tt.wantDefs) {
				t.Errorf("Definitions = %v, want %v", defs, tt.wantDefs)
			}
		})
	}
}

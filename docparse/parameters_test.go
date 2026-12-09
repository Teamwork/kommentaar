package docparse

import (
	"reflect"
	"testing"
)

func TestParameters(t *testing.T) {
	useTestdataGOPATH(t)
	const file = "./testdata/src/paramsuse/use.go"

	type param struct {
		Name        string
		Required    bool
		Description string
	}
	tests := []struct {
		context, lookup string
		want            []param
	}{
		{"path", "params.P", []param{
			{"id", true, ""},
			{"slug", true, "Slug of the thing."},
		}},
		{"query", "params.Q", []param{
			{"b", true, "B is first."},
			{"a", false, ""},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.context, func(t *testing.T) {
			prog := NewProgram(false)
			ref, _, err := getReference(prog, tt.context, true, false, tt.lookup, file)
			if err != nil {
				t.Fatal(err)
			}
			r := &Ref{Reference: ref.Lookup}

			params, err := prog.Parameters(r)
			if err != nil {
				t.Fatal(err)
			}
			var got []param
			for _, p := range params {
				got = append(got, param{p.Name, p.Required, p.Schema.Description})
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("\ngot:  %v\nwant: %v", got, tt.want)
			}

			params[0].Schema.Description = "changed"
			again, err := prog.Parameters(r)
			if err != nil {
				t.Fatal(err)
			}
			if again[0].Schema.Description == "changed" {
				t.Error("changing a Parameter's schema changed the Program")
			}
		})
	}

	t.Run("unknown", func(t *testing.T) {
		if _, err := NewProgram(false).Parameters(&Ref{Reference: "query:params.Nope"}); err == nil {
			t.Error("no error for a Reference the Program does not have")
		}
	})
}

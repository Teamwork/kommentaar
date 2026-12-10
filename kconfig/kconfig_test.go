package kconfig

import (
	"reflect"
	"testing"

	"github.com/teamwork/kommentaar/docparse"
	"github.com/teamwork/test"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name string
		in   []byte
	}{
		{"example", test.Read(t, "../config.example")},
		{"default-response", []byte(test.NormalizeIndent(`
			default-response 400: github.com/teamwork/kommentaar/docparse.Ref
			default-response 404 (application/json): net/mail.Address
		`))},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, clean := test.TempFile(t, string(tt.in))
			defer clean()

			prog := docparse.NewProgram(false)

			err := Load(prog, f)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
		})
	}
}

func TestParseMapTypes(t *testing.T) {
	tests := []struct {
		name      string
		in        string
		wantTypes map[string]string
		wantFlags map[string]docparse.MapTypeFlags
		wantErr   string
	}{
		{
			name:      "type only",
			in:        "sql.NullString string time.Time string",
			wantTypes: map[string]string{"sql.NullString": "string", "time.Time": "string"},
			wantFlags: map[string]docparse.MapTypeFlags{},
		},
		{
			name: "flags",
			in:   "a.Int int64 optional nullable a.Str string nullable a.Opt string optional a.Plain string",
			wantTypes: map[string]string{
				"a.Int": "int64", "a.Str": "string", "a.Opt": "string", "a.Plain": "string",
			},
			wantFlags: map[string]docparse.MapTypeFlags{
				"a.Int": {Optional: true, Nullable: true},
				"a.Str": {Nullable: true},
				"a.Opt": {Optional: true},
			},
		},
		{
			name:      "a later declaration replaces the flags",
			in:        "a.Int int64 optional nullable\nmap-types\n\ta.Int string",
			wantTypes: map[string]string{"a.Int": "string"},
			wantFlags: map[string]docparse.MapTypeFlags{},
		},
		{
			name:    "unknown flag",
			in:      "a.Int int64 nulable",
			wantErr: "map-types: \"nulable\" is not a flag",
		},
		{
			name:    "unknown flag before an entry",
			in:      "a.Int int64 nulable a.Str string",
			wantErr: "map-types: \"nulable\" is not a flag",
		},
		{
			name:    "entry without a type",
			in:      "a.Int int64 a.Str",
			wantErr: "map-types: \"a.Str\" has no type",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, clean := test.TempFile(t, "map-types\n\t"+tt.in+"\n")
			defer clean()

			prog := docparse.NewProgram(false)
			err := Load(prog, f)
			if !test.ErrorContains(err, tt.wantErr) {
				t.Fatalf("wrong error\nout:  %v\nwant: %v", err, tt.wantErr)
			}
			if tt.wantErr != "" {
				return
			}
			if !reflect.DeepEqual(prog.Config.MapTypes, tt.wantTypes) {
				t.Errorf("MapTypes = %v, want %v", prog.Config.MapTypes, tt.wantTypes)
			}
			if !reflect.DeepEqual(prog.Config.MapTypeFlags, tt.wantFlags) {
				t.Errorf("MapTypeFlags = %v, want %v", prog.Config.MapTypeFlags, tt.wantFlags)
			}
		})
	}
}

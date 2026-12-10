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

func TestParseMapFormats(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    map[string]string
		wantErr string
	}{
		{
			name: "blocks merge and the last declaration wins",
			in:   "map-format\n\ta.T date\n\tb.T date\nmap-format\n\tb.T date-time\n",
			want: map[string]string{"a.T": "date", "b.T": "date-time"},
		},
		{
			name: "a key repeated in one block",
			in:   "map-format\n\tb.T date\n\tb.T date-time\n",
			want: map[string]string{"b.T": "date-time"},
		},
		{
			name:    "empty block",
			in:      "map-format\n",
			wantErr: "map-format: no entries",
		},
		{
			name:    "uneven",
			in:      "map-format\n\ta.T\n",
			wantErr: "map-format: uneven number of arguments: 1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, clean := test.TempFile(t, tt.in)
			defer clean()

			prog := docparse.NewProgram(false)
			err := Load(prog, f)
			if !test.ErrorContains(err, tt.wantErr) {
				t.Fatalf("wrong error\nout:  %v\nwant: %v", err, tt.wantErr)
			}
			if tt.wantErr != "" {
				return
			}
			if !reflect.DeepEqual(prog.Config.MapFormats, tt.want) {
				t.Errorf("MapFormats = %v, want %v", prog.Config.MapFormats, tt.want)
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
			name:      "flags of a key repeated in one block replace the earlier ones",
			in:        "a.Int int64 optional\n\ta.Int int64 nullable",
			wantTypes: map[string]string{"a.Int": "int64"},
			wantFlags: map[string]docparse.MapTypeFlags{"a.Int": {Nullable: true}},
		},
		{
			name:    "empty block",
			in:      "",
			wantErr: "map-types: no entries",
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

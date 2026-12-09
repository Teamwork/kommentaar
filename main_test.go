package main

import (
	"bytes"
	"flag"
	"go/build"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/teamwork/kommentaar/docparse"
	"github.com/teamwork/kommentaar/html"
	"github.com/teamwork/kommentaar/kconfig"
	"github.com/teamwork/kommentaar/openapi2"
	"github.com/teamwork/kommentaar/openapi3"
	"github.com/teamwork/test"
	"github.com/teamwork/test/diff"
)

// Just basic sanity test to make sure it doesn't error out or something.
func TestStart(t *testing.T) {
	os.Args = []string{"", "-config", "config.example", "./example/..."}
	flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError)

	stdout = bytes.NewBufferString("")
	_, err := start()
	if err != nil {
		t.Error(err)
	}
}

func TestOpenAPI2(t *testing.T) {
	tests, err := os.ReadDir("./testdata/openapi2/src")
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range tests {
		t.Run(tt.Name(), func(t *testing.T) {
			path := "./testdata/openapi2/src/" + tt.Name()

			want, err := os.ReadFile(path + "/want.yaml")
			if err != nil && !os.IsNotExist(err) {
				t.Fatalf("could not read output: %v", err)
			}
			want = append(bytes.TrimSpace(want), '\n')

			wantJSON, err := os.ReadFile(path + "/want.json")
			if err != nil && !os.IsNotExist(err) {
				t.Fatalf("could not read output: %v", err)
			}
			wantJSON = append(bytes.TrimSpace(wantJSON), '\n')

			wantErr, err := os.ReadFile(path + "/wantErr")
			if err != nil && !os.IsNotExist(err) {
				t.Fatalf("could not read wantErr: %v", err)
			}
			wantErr = bytes.TrimSpace(wantErr)

			wd, _ := os.Getwd()
			build.Default.GOPATH = filepath.Join(wd, "/testdata/openapi2")

			prog := docparse.NewProgram(false)
			prog.Config.Title = "x"
			prog.Config.Version = "x"
			prog.Config.Packages = []string{"./testdata/openapi2/src/" + tt.Name()}
			prog.Config.Output = openapi2.WriteYAML
			prog.Config.StructTag = "json"

			// Allow test to override config
			testConfig := path + "/test.conf"
			if _, err := os.Stat(testConfig); err == nil {
				if err := kconfig.Load(prog, testConfig); err != nil {
					t.Fatalf("test.conf: %v", err)
				}
			}

			outBuf := bytes.NewBuffer(nil)
			err = docparse.FindComments(outBuf, prog)
			if !test.ErrorContains(err, string(wantErr)) {
				t.Fatalf("wrong error\nout:  %v\nwant: %v", err, string(wantErr))
			}
			out := strings.TrimSpace(outBuf.String()) + "\n"

			d := diff.TextDiff(string(want), out)
			if d != "" {
				t.Errorf("incorrect output: \n%s", out)
				t.Fatalf("diff\n%v", d)
			}

			if len(wantErr) == 0 {
				// The writers must leave the Program as they found it.
				if err := openapi3.WriteYAML(io.Discard, prog); err != nil {
					t.Fatal(err)
				}
				if err := html.WriteHTML(io.Discard, prog); err != nil {
					t.Fatal(err)
				}
				again := bytes.NewBuffer(nil)
				if err := openapi2.WriteYAML(again, prog); err != nil {
					t.Fatal(err)
				}
				if d := diff.TextDiff(out, strings.TrimSpace(again.String())+"\n"); d != "" {
					t.Fatalf("second write differs\n%v", d)
				}
			}

			if len(wantJSON) > 1 {
				prog.Config.Output = openapi2.WriteJSONIndent
				outBuf := bytes.NewBuffer(nil)
				err = docparse.FindComments(outBuf, prog)
				if err != nil {
					t.Fatalf("JSON error: %v", err)
				}
				out := strings.TrimSpace(outBuf.String()) + "\n"

				d := diff.TextDiff(string(wantJSON), out)
				if d != "" {
					t.Fatalf("wrong JSON output\n%v", d)
				}
			}
		})
	}
}

func TestOpenAPI3(t *testing.T) {
	tests, err := os.ReadDir("./testdata/openapi2/src")
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range tests {
		t.Run(tt.Name(), func(t *testing.T) {
			path := "./testdata/openapi2/src/" + tt.Name()
			golden := path + "/want3.yaml"

			want, err := os.ReadFile(golden)
			if os.IsNotExist(err) {
				t.Skipf("no %s", golden)
			}
			if err != nil {
				t.Fatalf("could not read golden: %v", err)
			}
			want = append(bytes.TrimSpace(want), '\n')

			wd, _ := os.Getwd()
			build.Default.GOPATH = filepath.Join(wd, "/testdata/openapi2")

			prog := docparse.NewProgram(false)
			prog.Config.Title = "x"
			prog.Config.Version = "x"
			prog.Config.Packages = []string{path}
			prog.Config.StructTag = "json"

			testConfig := path + "/test.conf"
			if _, err := os.Stat(testConfig); err == nil {
				if err := kconfig.Load(prog, testConfig); err != nil {
					t.Fatalf("test.conf: %v", err)
				}
			}
			prog.Config.Output = openapi3.WriteYAML

			outBuf := bytes.NewBuffer(nil)
			if err := docparse.FindComments(outBuf, prog); err != nil {
				t.Fatalf("FindComments: %v", err)
			}
			out := strings.TrimSpace(outBuf.String()) + "\n"

			if os.Getenv("UPDATE_GOLDEN") != "" {
				if err := os.WriteFile(golden, []byte(out), 0o600); err != nil {
					t.Fatal(err)
				}
				return
			}

			if d := diff.TextDiff(string(want), out); d != "" {
				t.Fatalf("incorrect output\n%s\ndiff\n%v", out, d)
			}
		})
	}
}

// TestRescan scans one package and then another with the same Program, as the
// HTML server does on each request: the second scan must give what a first
// scan gives, so it keeps the default responses and none of the first
// package's types.
func TestRescan(t *testing.T) {
	wd, _ := os.Getwd()
	build.Default.GOPATH = filepath.Join(wd, "/testdata/openapi2")
	const src = "./testdata/openapi2/src/"

	prog := docparse.NewProgram(false)
	prog.Config.Title = "x"
	prog.Config.Version = "x"
	prog.Config.StructTag = "json"
	prog.Config.Output = openapi2.WriteYAML
	if err := kconfig.Load(prog, src+"resp-default/test.conf"); err != nil {
		t.Fatal(err)
	}

	prog.Config.Packages = []string{src + "prefix"}
	if err := docparse.FindComments(io.Discard, prog); err != nil {
		t.Fatal(err)
	}

	prog.Config.Packages = []string{src + "resp-default"}
	out := bytes.NewBuffer(nil)
	if err := docparse.FindComments(out, prog); err != nil {
		t.Fatal(err)
	}

	want, err := os.ReadFile(src + "resp-default/want.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if d := diff.TextDiff(strings.TrimSpace(string(want)), strings.TrimSpace(out.String())); d != "" {
		t.Errorf("second scan differs from a first scan\n%v", d)
	}
	if _, ok := prog.Definitions()["prefix.resp"]; ok {
		t.Error("the HTML output still lists prefix.resp from the first scan")
	}
}

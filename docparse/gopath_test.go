package docparse

import (
	"go/build"
	"testing"
)

// useTestdataGOPATH points go/build at ./testdata until the test ends.
func useTestdataGOPATH(t *testing.T) {
	t.Helper()
	orig := build.Default.GOPATH
	build.Default.GOPATH = "./testdata"
	t.Cleanup(func() { build.Default.GOPATH = orig })
}

package docparse

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/teamwork/utils/v2/goutil"
	"golang.org/x/tools/go/packages"
)

// typeSource finds the Go packages, files and declarations that a Program
// names, and keeps what it has found for the rest of the Program's run.
type typeSource struct {
	pkgs  sync.Map // By import path or name: pkgResult.
	files sync.Map // By full path: *ast.File.
	decls map[string][]declCache

	importPackage func(string, build.ImportMode) (*build.Package, error)
}

func newTypeSource() *typeSource {
	return &typeSource{
		decls:         make(map[string][]declCache),
		importPackage: goutil.ResolvePackage,
	}
}

// preload resolves all imported packages in one packages.Load call and
// stores their packages and declarations before endpoint processing.
func (s *typeSource) preload(parsed []parsedFile) {
	seen := make(map[string]bool)
	var importPaths []string
	for _, pf := range parsed {
		if pf.astFile == nil {
			continue
		}
		for _, imp := range pf.astFile.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if !seen[p] && p != "C" {
				seen[p] = true
				importPaths = append(importPaths, p)
			}
		}
	}
	if len(importPaths) == 0 {
		return
	}

	pkgs, err := packages.Load(
		&packages.Config{Mode: packages.NeedName | packages.NeedFiles},
		importPaths...,
	)
	if err != nil {
		return
	}

	for _, pkg := range pkgs {
		if pkg.PkgPath == "" || len(pkg.GoFiles) == 0 {
			continue
		}
		s.storeLoaded(pkg)
	}
}

func (s *typeSource) storeLoaded(pkg *packages.Package) {
	var baseNames []string
	for _, f := range pkg.GoFiles {
		baseNames = append(baseNames, filepath.Base(f))
	}
	bp := &build.Package{
		Dir:        filepath.Dir(pkg.GoFiles[0]),
		GoFiles:    baseNames,
		Name:       pkg.Name,
		ImportPath: pkg.PkgPath,
	}
	s.pkgs.Store(pkg.PkgPath, pkgResult{pkg: bp})
	s.getDecls(bp, pkg.PkgPath) //nolint:errcheck
}

type declCache struct {
	ts   *ast.TypeSpec
	vs   *ast.ValueSpec
	file string
}

// findType attempts to find a type.
//
// currentFile is the current file being parsed.
//
// pkgPath is the package path of the type you want to find. It can either be a
// fully qualified path (i.e. "github.com/user/pkg") or a package from the
// currentPkg imports (i.e. "models" will resolve to "github.com/desk/models" if
// that is imported in currentPkg).
func (s *typeSource) findType(currentFile, pkgPath, name string) (
	ts *ast.TypeSpec,
	filePath string,
	importPath string,
	err error,
) {
	dbg("findType: file: %#v, pkgPath: %#v, name: %#v", currentFile, pkgPath, name)
	resolvedPath, pkg, err := s.resolvePackage(currentFile, pkgPath)
	if err != nil {
		return nil, "", "", fmt.Errorf("could not resolve package: %v", err)
	}

	decls, err := s.getDecls(pkg, resolvedPath)
	if err != nil {
		return nil, "", "", err
	}

	for _, ts := range decls {
		if ts.ts == nil {
			continue
		}
		if ts.ts.Name.Name == name {
			impPath := pkg.ImportPath
			if impPath == "." {
				// build.ImportDir doesn't know the module import path. Derive it
				// from go.mod so same-package cross-references resolve correctly.
				if modPath, err := moduleImportPath(pkg.Dir); err == nil {
					impPath = modPath
				} else {
					impPath = pkg.Name
				}
			}
			return ts.ts, ts.file, impPath, nil
		}
	}

	return nil, "", "", fmt.Errorf("could not find type %#v in package %#v",
		name, resolvedPath)
}

// moduleImportPath returns the Go import path for dir by walking up to find
// go.mod and computing the path relative to the module root.
func moduleImportPath(dir string) (string, error) {
	// Walk up looking for go.mod.
	d := dir
	for {
		gomod := filepath.Join(d, "go.mod")
		if data, err := os.ReadFile(gomod); err == nil {
			// Extract module path from "module <path>" line.
			for _, line := range strings.SplitN(string(data), "\n", 20) {
				line = strings.TrimSpace(line)
				if strings.HasPrefix(line, "module ") {
					modName := strings.TrimSpace(strings.TrimPrefix(line, "module "))
					rel, err := filepath.Rel(d, dir)
					if err != nil || rel == "." {
						return modName, nil
					}
					return modName + "/" + filepath.ToSlash(rel), nil
				}
			}
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return "", fmt.Errorf("go.mod not found")
}

func (s *typeSource) findValue(currentFile, pkgPath, name string) (
	vs *ast.ValueSpec,
	filePath string,
	importPath string,
	err error,
) {
	dbg("findValue: file: %#v, pkgPath: %#v, name: %#v", currentFile, pkgPath, name)
	resolvedPath, pkg, err := s.resolvePackage(currentFile, pkgPath)
	if err != nil {
		return nil, "", "", fmt.Errorf("could not resolve package: %v", err)
	}

	decls, err := s.getDecls(pkg, resolvedPath)
	if err != nil {
		return nil, "", "", err
	}

	for _, decl := range decls {
		if decl.vs == nil {
			continue
		}
		for _, ident := range decl.vs.Names {
			if ident.Name == name {
				impPath := pkg.ImportPath
				if impPath == "." {
					impPath = pkg.Name
				}
				return decl.vs, decl.file, impPath, nil
			}
		}
	}

	return nil, "", "", fmt.Errorf("could not find value %#v in package %#v",
		name, resolvedPath)
}

type pkgResult struct {
	pkg *build.Package
	err error
}

// resolveWithFallback resolves a package with vendor-aware lookup,
// falling back to build.IgnoreVendor, and caches both success and failure.
func (s *typeSource) resolveWithFallback(pkgPath string) (*build.Package, error) {
	if v, ok := s.pkgs.Load(pkgPath); ok {
		r := v.(pkgResult)
		return r.pkg, r.err
	}
	pkg, err := s.importPackage(pkgPath, 0)
	if err != nil {
		if pkg2, err2 := s.importPackage(pkgPath, build.IgnoreVendor); err2 == nil {
			s.pkgs.Store(pkgPath, pkgResult{pkg: pkg2})
			return pkg2, nil
		} else {
			s.pkgs.Store(pkgPath, pkgResult{err: err2})
			return nil, err2
		}
	}
	s.pkgs.Store(pkgPath, pkgResult{pkg: pkg})
	return pkg, nil
}

func (s *typeSource) resolvePackage(currentFile, pkgPath string) (
	resolvedPath string, pkg *build.Package, err error,
) {
	resolvedPath = pkgPath

	// go/build runs go list for each lookup, and an import name such as
	// An import name such as "mypkg" never resolves as a path, so try the file's imports first.
	if currentFile != "" && !strings.Contains(pkgPath, "/") {
		r, rerr := goutil.ResolveImport(currentFile, pkgPath)
		if rerr == nil && r != "" && r != "." && r != pkgPath {
			if p, perr := s.resolveWithFallback(r); perr == nil {
				return r, p, nil
			}
		}
	}

	pkg, err = s.resolveWithFallback(pkgPath)
	if err != nil && currentFile != "" {
		resolved, resolveErr := goutil.ResolveImport(currentFile, pkgPath)
		if resolveErr != nil {
			return "", nil, resolveErr
		}
		if resolved != "" {
			resolvedPath = resolved
			pkg, err = s.resolveWithFallback(resolvedPath)
		}
	}
	if err != nil {
		return "", nil, err
	}
	return resolvedPath, pkg, nil
}

func (s *typeSource) getDecls(pkg *build.Package, pkgPath string) ([]declCache, error) {
	// Try to load from cache.
	decls, ok := s.decls[pkgPath]
	if ok {
		return decls, nil
	}

	dbg("getDecls: parsing dir %#v: %#v", pkg.Dir, pkg.GoFiles)

	type fileResult struct {
		path    string
		astFile *ast.File
		err     error
	}
	results := make([]fileResult, len(pkg.GoFiles))
	var wg sync.WaitGroup
	for i, name := range pkg.GoFiles {
		fullPath := filepath.Join(pkg.Dir, name)
		if v, ok := s.files.Load(fullPath); ok {
			results[i] = fileResult{path: fullPath, astFile: v.(*ast.File)}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			fset := token.NewFileSet()
			f, parseErr := parser.ParseFile(fset, fullPath, nil, parser.ParseComments)
			if f != nil && parseErr == nil {
				s.files.Store(fullPath, f)
			}
			results[i] = fileResult{path: fullPath, astFile: f, err: parseErr}
		}()
	}
	wg.Wait()

	for _, r := range results {
		if r.err != nil {
			return nil, fmt.Errorf("parse error: %v", r.err)
		}
		if r.astFile == nil {
			continue
		}
		for _, d := range r.astFile.Decls {
			// Only need to cache *ast.GenDecl with what we're interested in.
			if gd, ok := d.(*ast.GenDecl); ok {
				for _, s := range gd.Specs {
					if ts, ok := s.(*ast.TypeSpec); ok {
						// For:
						//     // Comment!
						//     type Foo struct{}
						//
						// The "Comment!" is stored on the GenDecl.Doc, but for:
						//     type (
						//         // Comment!
						//         Foo struct{}
						//     )
						//
						// it's on the TypeSpec.Doc. Makes no sense to me either,
						// but this makes it more consistent and easier to access
						// since we only care about the TypeSpec.
						if ts.Doc == nil && gd.Doc != nil {
							ts.Doc = gd.Doc
						}
						decls = append(decls, declCache{ts: ts, file: r.path})
					}

					// Constants or variables, used for printing.
					if vs, ok := s.(*ast.ValueSpec); ok {
						decls = append(decls, declCache{vs: vs, file: r.path})
					}
				}
			}
		}
	}

	s.decls[pkgPath] = decls
	return decls, nil
}

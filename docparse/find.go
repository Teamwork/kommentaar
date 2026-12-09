package docparse

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"

	"github.com/teamwork/utils/v2/goutil"
	"github.com/teamwork/utils/v2/sliceutil"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/tools/go/packages"
)

// parsedFile holds the result of parsing a single source file.
type parsedFile struct {
	fset     *token.FileSet
	astFile  *ast.File
	relPath  string
	pkgPath  string
	fullPath string
	err      error
}

// FindComments finds all comments in the given paths or packages.
func FindComments(w io.Writer, prog *Program) error {
	prog.Endpoints = nil

	pkgs, err := goutil.Expand(prog.Config.Packages, packages.NeedName|packages.NeedFiles)
	if err != nil {
		return err
	}

	type fileJob struct {
		pkgName  string
		pkgPath  string
		fullPath string
	}
	var jobs []fileJob
	for _, pkg := range pkgs {
		if strings.HasSuffix(pkg.Name, "_test") {
			continue
		}
		for _, fullPath := range pkg.GoFiles {
			jobs = append(jobs, fileJob{
				pkgName:  pkg.Name,
				pkgPath:  pkg.PkgPath,
				fullPath: fullPath,
			})
		}
	}

	parsed := make([]parsedFile, len(jobs))
	var wg sync.WaitGroup
	wg.Add(len(jobs))
	for i, job := range jobs {
		go func() {
			defer wg.Done()
			relPath := job.pkgPath + "/" + filepath.Base(job.fullPath)
			fset := token.NewFileSet()
			f, parseErr := parser.ParseFile(fset, job.fullPath, nil, parser.ParseComments)
			parsed[i] = parsedFile{
				fset:     fset,
				astFile:  f,
				relPath:  relPath,
				pkgPath:  job.pkgPath,
				fullPath: job.fullPath,
				err:      parseErr,
			}
		}()
	}
	wg.Wait()

	// Only cache files without errors; ParseFile can return a partial AST with an error.
	for i := range parsed {
		if parsed[i].astFile != nil && parsed[i].err == nil {
			prog.types.files.Store(parsed[i].fullPath, parsed[i].astFile)
		}
	}

	for _, pkg := range pkgs {
		if !strings.HasSuffix(pkg.Name, "_test") && len(pkg.GoFiles) > 0 {
			prog.types.storeLoaded(pkg)
		}
	}
	prog.types.preload(parsed)

	allErr := []error{}
	for _, pf := range parsed {
		if pf.err != nil {
			allErr = append(allErr, pf.err)
			continue
		}

		for _, c := range pf.astFile.Comments {
			e, relLine, err := parseComment(prog, c.Text(), pf.pkgPath, pf.fullPath)
			if err != nil {
				p := pf.fset.Position(c.Pos())
				allErr = append(allErr, fmt.Errorf("%v:%v %v",
					pf.relPath, p.Line+relLine, err))
				continue
			}
			if e == nil || e[0] == nil {
				continue
			}
			e[0].Pos = pf.fset.Position(c.Pos())
			e[0].End = pf.fset.Position(c.End())

			// Copy info from main endpoint to aliases.
			for i, a := range e[1:] {
				s := *e[0]
				e[i+1] = &s
				e[i+1].Path = a.Path
				e[i+1].Method = a.Method
				e[i+1].Tags = a.Tags
			}

			prog.Endpoints = append(prog.Endpoints, e...)
		}
	}

	if len(allErr) > 0 {
		msg := ""
		for _, err := range allErr {
			msg += err.Error() + "\n"
		}
		return fmt.Errorf("%v\n%v errors occurred", msg, len(allErr))
	}

	// Sort endpoints by tags first, then method, and then path.
	key := func(e *Endpoint) string {
		return fmt.Sprintf("%v%v%v", e.Tags, e.Method, e.Path)
	}
	sort.Slice(prog.Endpoints, func(i, j int) bool {
		return key(prog.Endpoints[i]) < key(prog.Endpoints[j])
	})

	// It's probably better to call this per package or file, rather than once
	// for everything (much more memory-efficient for large packages). OTOH,
	// perhaps this is "good enough"?
	// Note: making this more efficient means http.ServeHTML is also harder.
	return prog.Config.Output(w, prog)
}

// ErrNotStruct is used when GetReference resolves to something that is not a
// struct.
type ErrNotStruct struct {
	TypeSpec *ast.TypeSpec
	msg      string
}

func (err ErrNotStruct) Error() string {
	return err.msg
}

// GetReference finds a type by name. It can either be in the current path
// ("SomeStruct"), a package path with a type (e.g.
// "example.com/bar.SomeStruct"), or something from an imported package (e.g.
// "models.SomeStruct").
//
// References are stored in prog.references. This also finds and stores all
// nested references, so for:
//
//	type Foo struct {
//	  Field Bar
//	}
//
// A GetReference("Foo", "") call will add two entries to prog.references: Foo
// and Bar (but only Foo is returned).
func GetReference(prog *Program, context string, isEmbed bool, lookup, filePath string) (*Reference, error) {
	ref, _, err := getReference(prog, context, false, isEmbed, lookup, filePath)
	return ref, err
}

// bodyShape is how a Directive uses a Reference: as is, as a slice, or
// wrapped in an object.
type bodyShape struct {
	isSlice bool
	wrapper string
}

// getReference is GetReference for a Reference that a Directive names when
// top is true.
func getReference(prog *Program, context string, top, isEmbed bool, lookup, filePath string) (*Reference, bodyShape, error) {
	top = top && isParam(context)
	var shape bodyShape
	if strings.HasPrefix(lookup, "[") && strings.HasSuffix(lookup, "]") && strings.Contains(lookup, ":") {
		shape.wrapper = strings.TrimPrefix(strings.Split(lookup, ":")[0], "[")
		lookup = strings.TrimSuffix(strings.Split(lookup, ":")[1], "]")
	}

	if strings.HasPrefix(lookup, "[") && string(lookup[1]) == "]" {
		shape.isSlice = true
		lookup = lookup[2:]
	}

	dbg("getReference: lookup: %#v -> filepath: %#v", lookup, filePath)
	name, pkg := ParseLookup(lookup, filePath)
	dbg("getReference: pkg: %#v -> name: %#v", pkg, name)

	// Find type. When pkg does not resolve from filePath, use the stored
	// reference with the key lookup, if there is one.
	ts, foundPath, resolvedPkg, err := prog.types.findType(filePath, pkg, name)
	if err != nil {
		if ref, ok := prog.references[keyPrefix(context, top)+lookup]; ok {
			return &ref, shape, nil
		}
		return nil, shape, err
	}
	pkg = resolvedPkg

	// Use the stored reference if there is one. The key comes from the
	// import path and not from lookup. Two files can give one package
	// different names, and two packages can have the same base name.
	if key, stored := referenceLookup(prog, context, top, pkg, name); stored {
		ref := prog.references[key]
		return &ref, shape, nil
	}

	var st *ast.StructType
	switch typ := ts.Type.(type) {
	case *ast.StructType:
		st = typ
	case *ast.InterfaceType:
		// dummy StructType, we'll just be using the doc from the interface.
		st = &ast.StructType{Fields: &ast.FieldList{}}
	case *ast.ArrayType:
		arLookup := fmt.Sprintf("[]%v.%v", pkg, exprToString(typ.Elt))
		if shape.wrapper != "" {
			arLookup = fmt.Sprintf("[%v:%v]", shape.wrapper, arLookup)
		}
		return getReference(prog, context, top, isEmbed, arLookup, filePath)
	case *ast.MapType:
		st = &ast.StructType{Fields: &ast.FieldList{}}
	default:
		return nil, shape, ErrNotStruct{ts, fmt.Sprintf(
			"%v is not a struct or interface but a %T", name, ts.Type)}
	}

	ref := Reference{
		Name:    name,
		Package: pkg,
		File:    foundPath,
		Context: context,
		IsEmbed: isEmbed,
		top:     top,
	}
	if ts.Doc != nil {
		ref.Info = strings.TrimSpace(ts.Doc.Text())
	}

	var tagName string
	switch ref.Context {
	case ctxPath, ctxQuery, ctxForm:
		tagName = ref.Context
	case ctxReq, ctxResp:
		tagName = prog.Config.StructTag
	default:
		return nil, shape, fmt.Errorf("invalid context: %q", context)
	}

	// Parse all the fields.
	// TODO(param): only reason we do this is to make things a bit easier during
	// refactor. We should pass st to structToSchema() or something.
	for _, f := range st.Fields.List {
		if f.Comment != nil && ref.Context != ctxPath {
			if hasTag(f.Comment.Text(), paramOmitDoc) {
				continue
			}
		}

		if len(f.Names) == 0 {
			// Skip embedded structs without tags; we merge them later.
			if f.Tag == nil {
				continue
			}

			// Skip embedded fields explicitly excluded from the schema
			// (e.g. `json:"-"`). The nested-walk loop below applies the
			// same skip; doing it here too avoids resolving a type we
			// will not emit, which matters for embeds whose underlying
			// type would otherwise pull in a large external graph.
			if goutil.TagName(f, tagName) == "-" {
				continue
			}

			switch t := f.Type.(type) {
			case *ast.Ident:
				err = resolveType(prog, context, false, t, "", pkg)
			case *ast.StarExpr:
				ex, _ := t.X.(*ast.Ident)
				err = resolveType(prog, context, false, ex, "", pkg)
			}

			if err != nil {
				return nil, shape, fmt.Errorf("could not lookup %s in %s: %s",
					err, f.Type, lookup)
			}
		}

		// Names is an array in cases like "Foo, Bar string".
		for _, fName := range f.Names {
			if !fName.IsExported() {
				if f.Tag != nil {
					tag := reflect.StructTag(strings.Trim(f.Tag.Value, "`")).Get(tagName)
					if tag != "" {
						return nil, shape, fmt.Errorf("not exported but has %q tag: %s.%s field %v",
							tagName, pkg, name, f.Names)
					}
				}

				continue
			}
			p := Param{
				Name:      fName.Name,
				KindField: f,
			}
			ref.Fields = append(ref.Fields, p)
		}
	}

	ref.Lookup, _ = referenceLookup(prog, context, top, pkg, name)
	prog.references[ref.Lookup] = ref
	var (
		nested       []nestedEmbed
		nestedTagged []*ast.Field
	)

	// Scan all fields of f if it refers to a struct. Do this after storing the
	// reference in prog.references to prevent cyclic lookup issues.
	for _, f := range st.Fields.List {
		if f.Comment != nil && ref.Context != ctxPath {
			if hasTag(f.Comment.Text(), paramOmitDoc) {
				continue
			}
		}

		var isEmbed bool
		if len(f.Names) == 0 {
			isEmbed = true
		}

		if goutil.TagName(f, tagName) == "-" {
			continue
		}
		if !isEmbed {
			exp := false
			for _, fName := range f.Names {
				if fName.IsExported() {
					exp = true
					break
				}
			}
			if !exp {
				continue
			}
		}

		nestLookup, err := findNested(prog, context, isEmbed, f, foundPath, pkg)
		if err != nil {
			return nil, shape, fmt.Errorf("\n  findNested: %v", err)
		}
		if isEmbed {
			if f.Tag == nil {
				_, isPtr := f.Type.(*ast.StarExpr)
				nested = append(nested, nestedEmbed{lookup: nestLookup, isPtr: isPtr})
			} else if len(f.Names) == 0 {
				nestedTagged = append(nestedTagged, f)
			}
		}
	}

	// Add in embedded structs with a tag.
	for _, n := range nestedTagged {
		ename := cases.Title(language.English).String(goutil.TagName(n, tagName))
		n.Names = []*ast.Ident{{
			Name: ename,
		}}
		ref.Fields = append(ref.Fields, Param{
			Name:      ename,
			KindField: n,
		})
	}

	// Convert to JSON Schema.
	schema, err := structToSchema(prog, name, tagName, ref)
	if err != nil {
		return nil, shape, fmt.Errorf("%v can not be converted to JSON schema: %v", name, err)
	}
	ref.Schema = schema

	if err := applyFieldWhitelists(prog, name, tagName, &ref); err != nil {
		return nil, shape, err
	}

	mergeEmbeds(prog, &ref, st.Fields.List, nested, tagName)

	prog.references[ref.Lookup] = ref

	return &ref, shape, nil
}

func isParam(context string) bool {
	return context == ctxPath || context == ctxQuery || context == ctxForm
}

// location gives the Location of context. A request body and a response body
// share one.
func location(context string) string {
	if isParam(context) {
		return context
	}
	return "body"
}

// keyPrefix gives the prefix of the prog.references key of a Reference. Only
// the struct that a path, query or form Directive names has one: it is never a
// Definition. The key of any other Reference is its Definition name.
func keyPrefix(context string, top bool) string {
	if top {
		return context + ":"
	}
	return ""
}

// referenceLookup gives the prog.references key for the type name in the
// package at importPath, used in the Location of context, and reports whether
// that key holds it already. Two References with the same base name, from two
// packages or two Locations, get "report.Nested" and "report.Nested2".
func referenceLookup(prog *Program, context string, top bool, importPath, name string) (lookup string, stored bool) {
	base := keyPrefix(context, top) + path.Base(importPath) + "." + name
	lookup = base
	for i := 2; ; i++ {
		ref, ok := prog.references[lookup]
		if !ok {
			return lookup, false
		}
		if ref.Package == importPath && ref.Name == name &&
			location(ref.Context) == location(context) && ref.top == top {
			return lookup, true
		}
		lookup = fmt.Sprintf("%s%d", base, i)
	}
}

func applyFieldWhitelists(prog *Program, name, tagName string, ref *Reference) error {
	changed := false
	for _, p := range ref.Schema.Properties {
		if len(p.FieldWhitelist) == 0 {
			continue
		}
		changed = true
		split := strings.Split(p.Reference, ".")
		lookupStruct := strings.Join(split[:len(split)-1], ".")
		if lookupStruct != "" {
			lookupStruct += "."
		}
		for i, f := range ref.Fields {
			if lookupStruct+f.Name != p.Reference {
				continue
			}
			reference, ok := prog.references[p.Reference]
			if !ok {
				return fmt.Errorf("could not get referenced struct %s", p.Reference)
			}
			fields := []*ast.Field{}
			for _, field := range reference.Fields {
				if sliceutil.Contains(p.FieldWhitelist, strings.ToLower(field.Name)) {
					fields = append(fields, field.KindField)
				}
			}
			ref.Fields[i] = Param{
				Name: f.Name,
				KindField: &ast.Field{
					Doc: &ast.CommentGroup{
						List: []*ast.Comment{{Slash: 0, Text: "//" + reference.Schema.Description}},
					},
					Names: f.KindField.Names,
					Type: &ast.StructType{
						Fields: &ast.FieldList{
							List: fields,
						},
					},
					Tag:     f.KindField.Tag,
					Comment: f.KindField.Comment,
				},
			}
		}
	}
	if changed {
		schema, err := structToSchema(prog, name, tagName, *ref)
		if err != nil {
			return fmt.Errorf("%v can not be converted to JSON schema: %v", name, err)
		}
		ref.Schema = schema
	}
	return nil
}

// mergeEmbeds merges the fields, properties and required keys of the untagged
// embeds into ref.
func mergeEmbeds(prog *Program, ref *Reference, fields []*ast.Field, nested []nestedEmbed, tagName string) {
	keys := structKeys(fields, tagName)
	for _, n := range nested {
		for name, k := range prog.jsonKeys[n.lookup] {
			k.depth++
			addKey(keys, name, k)
		}
	}
	prog.jsonKeys[ref.Lookup] = keys

	for _, n := range nested {
		embedded := prog.references[n.lookup]
		ref.Fields = append(ref.Fields, embedded.Fields...)

		if embedded.Schema == nil {
			continue
		}

		// encoding/json does not write the fields of a nil embedded pointer,
		// so only an explicit {required} applies there.
		var explicit []string
		if n.isPtr {
			explicit = explicitRequired(embedded.Fields, tagName)
		}
		for _, name := range embedded.Schema.Required {
			if n.isPtr && !sliceutil.Contains(explicit, name) {
				continue
			}
			k, ok := prog.jsonKeys[n.lookup][name]
			if !ok {
				continue
			}
			k.depth++
			if dominant(keys[name], k) {
				ref.Schema.Required = append(ref.Schema.Required, name)
			}
		}
		for k, v := range embedded.Schema.Properties {
			if _, ok := ref.Schema.Properties[k]; !ok {
				ref.Schema.Properties[k] = v
			}
		}
	}
}

// nestedEmbed is an untagged embedded struct whose fields merge into the parent.
type nestedEmbed struct {
	lookup string
	isPtr  bool
}

// jsonKey tells where encoding/json finds a key in a struct: the smallest
// depth of the fields with the key, the number of fields at that depth, and
// how many of them have a tag.
type jsonKey struct {
	depth, fields, tagged int
}

// addKey adds k to the key name in keys. Only the fields at the smallest depth
// count.
func addKey(keys map[string]jsonKey, name string, k jsonKey) {
	cur, ok := keys[name]
	switch {
	case !ok || k.depth < cur.depth:
		keys[name] = k
	case k.depth == cur.depth:
		cur.fields += k.fields
		cur.tagged += k.tagged
		keys[name] = cur
	}
}

// dominant reports if encoding/json uses the field k of an embed, when all is
// the same key in the parent.
func dominant(all, k jsonKey) bool {
	return k.depth == all.depth && (all.fields == 1 || all.tagged == 1 && k.tagged == 1)
}

// structKeys returns the keys of the direct fields. It includes the {omitdoc}
// fields, because encoding/json writes them.
func structKeys(fields []*ast.Field, tagName string) map[string]jsonKey {
	keys := map[string]jsonKey{}
	for _, f := range fields {
		if len(f.Names) == 0 {
			if name, tagged := jsonName(f, "", tagName); tagged && name != "-" {
				addKey(keys, name, jsonKey{fields: 1, tagged: 1})
			}
			continue
		}
		for _, n := range f.Names {
			if !n.IsExported() {
				continue
			}
			name, tagged := jsonName(f, n.Name, tagName)
			if name == "-" {
				continue
			}
			k := jsonKey{fields: 1}
			if tagged {
				k.tagged = 1
			}
			addKey(keys, name, k)
		}
	}
	return keys
}

// jsonName returns the key of the field goName, and if the tag sets it.
func jsonName(f *ast.Field, goName, tagName string) (string, bool) {
	if f.Tag != nil {
		tag := reflect.StructTag(strings.Trim(f.Tag.Value, "`")).Get(tagName)
		if name, _, _ := strings.Cut(tag, ","); name != "" {
			return name, true
		}
	}
	return goName, false
}

func explicitRequired(fields []Param, tagName string) []string {
	var keys []string
	for _, p := range fields {
		if !isTagRequired(p.KindField) {
			continue
		}
		k, _ := jsonName(p.KindField, p.Name, tagName)
		keys = append(keys, k)
	}
	return keys
}

func findNested(prog *Program, context string, isEmbed bool, f *ast.Field, filePath, pkg string) (string, error) {
	var name *ast.Ident

	sw := f.Type
start:
	switch typ := sw.(type) {

	// Pointer type; we don't really care about this for now, so just read over
	// it.
	case *ast.StarExpr:
		sw = typ.X
		goto start

	// Simple identifiers such as "string", "int", "MyType", etc.
	case *ast.Ident:
		if !goutil.PredeclaredType(typ.Name) {
			name = typ
		}

	// An expression followed by a selector, e.g. "pkg.foo"
	case *ast.SelectorExpr:
		pkgSel, ok := typ.X.(*ast.Ident)
		if !ok {
			return "", fmt.Errorf("typ.X is not ast.Ident: %#v", typ.X)
		}
		name = typ.Sel
		pkg = pkgSel.Name

	// Array and slices.
	case *ast.ArrayType:
		asw := typ.Elt

	arrayStart:
		switch elementType := asw.(type) {

		// Ignore *
		case *ast.StarExpr:
			asw = elementType.X
			goto arrayStart

		// Simple identifier
		case *ast.Ident:
			if !goutil.PredeclaredType(elementType.Name) {
				name = elementType
			}

		// "pkg.foo"
		case *ast.SelectorExpr:
			pkgSel, ok := elementType.X.(*ast.Ident)
			if !ok {
				return "", fmt.Errorf("elementType.X is not ast.Ident: %#v",
					elementType.X)
			}
			name = elementType.Sel
			pkg = pkgSel.Name
		}

	case *ast.MapType:
		msw := typ.Value

	mapStart: // I feel dirty doing this...  :/
		switch elementType := msw.(type) {

		// Ignore *
		case *ast.StarExpr:
			msw = elementType.X
			goto mapStart

		// Simple identifier
		case *ast.Ident:
			if !goutil.PredeclaredType(elementType.Name) {
				name = elementType
			}

		// "pkg.foo"
		case *ast.SelectorExpr:
			pkgSel, ok := elementType.X.(*ast.Ident)
			if !ok {
				return "", fmt.Errorf("elementType.X is not ast.Ident: %#v",
					elementType.X)
			}
			name = elementType.Sel
			pkg = pkgSel.Name
		}
	}

	if name == nil {
		return "", nil
	}

	lookup := pkg + "." + name.Name
	if i := strings.LastIndex(pkg, "/"); i > -1 {
		lookup = pkg[i+1:] + "." + name.Name
	}

	// Don't need to add stuff we map to Go primitives.
	if x, _ := MapType(prog, lookup); x != "" {
		return lookup, nil
	}

	// Make the key from the import path of the package that declares the
	// type.
	_, _, importPath, err := prog.types.findType(filePath, pkg, name.Name)
	if err != nil {
		return "", fmt.Errorf("%v.%v: %v", pkg, name, err)
	}
	key, stored := referenceLookup(prog, context, false, importPath, name.Name)
	if !stored {
		if err := resolveType(prog, context, isEmbed, name, filePath, pkg); err != nil {
			return "", fmt.Errorf("%v.%v: %v", pkg, name, err)
		}
	}
	return key, nil
}

// Add the type declaration to references.
func resolveType(prog *Program, context string, isEmbed bool, typ *ast.Ident, filePath, pkg string) error {
	var ts *ast.TypeSpec
	if typ.Obj == nil {
		var err error
		ts, _, _, err = prog.types.findType(filePath, pkg, typ.Name)
		if err != nil {
			return err
		}
	} else {
		var ok bool
		ts, ok = typ.Obj.Decl.(*ast.TypeSpec)
		if !ok {
			return fmt.Errorf("resolveType: not a type declaration but %T",
				typ.Obj.Decl)
		}
	}

	// Only need to add struct types. Stuff like "type Foo string" gets added as
	// simply a string.
	_, ok := ts.Type.(*ast.StructType)
	if !ok {
		return nil
	}

	// This sets prog.references
	lookup := pkg + "." + typ.Name
	_, err := GetReference(prog, context, isEmbed, lookup, filePath)
	return err
}

// ParseLookup for the package and name, if lookup is an imported path e.g
// models.Foo then:
// pkg: models, name: Foo
// in the case of current package the filePath is used, e.g:
// pkg: Dir(filePath), name: Foofunc ParseLookup(lookup string, filePath string) (name, pkg string) {
func ParseLookup(lookup string, filePath string) (name, pkg string) {
	if c := strings.LastIndex(lookup, "."); c > -1 {
		// imported path: models.Foo
		return lookup[c+1:], lookup[:c]
	}

	// Current package: Foo
	return lookup, path.Dir(filePath)
}

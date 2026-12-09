package docparse

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"

	"github.com/teamwork/utils/v2/goutil"
	"github.com/teamwork/utils/v2/sliceutil"
	"gopkg.in/yaml.v3"
)

// The Schema Object allows the definition of input and output data types.
type Schema struct {
	Reference   string   `json:"$ref,omitempty" yaml:"$ref,omitempty"`
	Title       string   `json:"title,omitempty" yaml:"title,omitempty"`
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
	Type        string   `json:"type,omitempty" yaml:"type,omitempty"`
	Enum        []string `json:"enum,omitempty" yaml:"enum,omitempty"`
	Format      string   `json:"format,omitempty" yaml:"format,omitempty"`
	Required    []string `json:"required,omitempty" yaml:"required,omitempty"`
	Default     string   `json:"default,omitempty" yaml:"default,omitempty"`
	Minimum     int      `json:"minimum,omitempty" yaml:"minimum,omitempty"`
	Maximum     int      `json:"maximum,omitempty" yaml:"maximum,omitempty"`
	Readonly    *bool    `json:"readOnly,omitempty" yaml:"readOnly,omitempty"`
	// Nullable says the field may be sent as JSON null, which for a pointer
	// field is a state of its own rather than an absent value. This is the
	// OpenAPI 3 spelling; the openapi2 package moves it to XNullable, which
	// is how Swagger 2.0 spells the same thing.
	Nullable  *bool `json:"nullable,omitempty" yaml:"nullable,omitempty"`
	XNullable *bool `json:"x-nullable,omitempty" yaml:"x-nullable,omitempty"`

	FieldWhitelist []string `json:"field-whitelist,omitempty" yaml:"field-whitelist,omitempty"`

	// Store array items; for primitives:
	//   "items": {"type": "string"}
	// or custom types:
	//   "items": {"$ref": "#/definitions/positiveInteger"},
	Items *Schema `json:"items,omitempty" yaml:"items,omitempty"`

	// Store structs.
	Properties map[string]*Schema `json:"properties,omitempty" yaml:"properties,omitempty"`
	// We will not forbid to add propreties to an struct, so instead of using the
	// bool value, we use the schema definition
	AdditionalProperties *Schema `json:"additionalProperties,omitempty" yaml:"additionalProperties,omitempty"`

	// Alternative shapes a value may take, for a field that is genuinely a union:
	// a Go `any` holding a string for one variant and a number for another.
	// Set by {oneof: ...} and {anyof: ...}.
	//
	// These reach the OpenAPI 3 output as `oneOf`/`anyOf`. Swagger 2.0 has no
	// keyword for alternatives, so the OpenAPI 2 output degrades them to prose in
	// `description` and leaves whatever `type` the field already had.
	OneOf []*Schema `json:"oneOf,omitempty" yaml:"oneOf,omitempty"`
	AnyOf []*Schema `json:"anyOf,omitempty" yaml:"anyOf,omitempty"`

	OmitDoc      bool   `json:"-" yaml:"-"` // {omitdoc}
	CustomSchema string `json:"-" yaml:"-"` // {schema: path}
}

// Convert a struct to a JSON schema.
func structToSchema(prog *Program, name, tagName string, ref Reference) (*Schema, error) {
	schema := &Schema{
		Title:       name,
		Description: ref.Info,
		Type:        "object",
		Properties:  map[string]*Schema{},
	}

	for _, p := range ref.Fields {
		if p.KindField == nil {
			return nil, fmt.Errorf("p.KindField is nil for %v", name)
		}

		name = goutil.TagName(p.KindField, tagName)

		if name == "-" {
			continue
		}
		if name == "" {
			fmt.Fprintf(os.Stderr, "empty `%s` tag for %s. tags value: %s\n", tagName, schema.Title, p.KindField.Tag.Value)
			name = p.Name
		}

		prop, err := fieldToSchema(prog, name, tagName, ref, p.KindField, nil)
		if err != nil {
			return nil, fmt.Errorf("cannot parse %v: %v", ref.Lookup, err)
		}

		if isTagRequired(p.KindField) {
			schema.Required = append(schema.Required, name)
		}

		if !sliceutil.Contains([]string{"path", "query", "form"}, ref.Context) {
			if prog.Config.InferRequired && isInferredRequired(p.KindField, tagName) &&
				!sliceutil.Contains(schema.Required, name) {
				schema.Required = append(schema.Required, name)
			}
		}

		if prop == nil {
			return nil, fmt.Errorf(
				"structToSchema: prop is nil for field %#v in %#v",
				name, ref.Lookup)
		}

		schema.Properties[name] = prop
	}

	return schema, nil
}

// isInferredRequired reports whether a struct field should be auto-marked as
// required when Config.InferRequired is enabled. A field is considered
// required unless it is a pointer, has `omitempty` in its struct tag, or
// has an explicit `{optional}` doc tag. Embedded fields (no field name)
// are never inferred — embedding is a structural concern, not a contract.
func isInferredRequired(f *ast.Field, tagName string) bool {
	if f == nil || len(f.Names) == 0 {
		return false
	}
	if _, ok := f.Type.(*ast.StarExpr); ok {
		return false
	}
	if f.Tag != nil {
		tag := reflect.StructTag(strings.Trim(f.Tag.Value, "`")).Get(tagName)
		for _, opt := range strings.Split(tag, ",")[1:] {
			if strings.TrimSpace(opt) == "omitempty" {
				return false
			}
		}
	}

	return !hasTag(fieldDoc(f), paramOptional)
}

// fieldDoc returns the doc comment of f, or else its trailing comment.
func fieldDoc(f *ast.Field) string {
	if f.Doc != nil {
		return f.Doc.Text()
	}
	if f.Comment != nil {
		return f.Comment.Text()
	}
	return ""
}

func isTagRequired(f *ast.Field) bool {
	_, tags := parseTags(fieldDoc(f))
	return sliceutil.Contains(tags, paramRequired)
}

const (
	paramRequired  = "required"
	paramOptional  = "optional"
	paramOmitEmpty = "omitempty"
	paramReadOnly  = "readonly"
	paramNullable  = "nullable"
	paramOmitDoc   = "omitdoc"
	paramEnum      = "enum"
)

func setTags(name, fName string, p *Schema, tags []string) error {
	for _, t := range tags {
		switch t {

		case paramOmitDoc:
			p.OmitDoc = true
		case paramRequired, paramOptional:
			// The parent reads these from the field.
		case paramOmitEmpty:
			// TODO: implement this (also load from struct tag?), but I don't
			// see any way to do that in the OpenAPI spec?
			return fmt.Errorf("omitempty not implemented yet")
		case paramReadOnly:
			t := true
			p.Readonly = &t
		case paramNullable:
			t := true
			p.Nullable = &t
		case paramEnum:
			// For this type of enum, we figure out the variations based on the type.
			p.Type = "enum"

		// Various string formats.
		// https://tools.ietf.org/html/draft-handrews-json-schema-validation-01#section-7.3
		case "datetime", "date-time", "date", "time", "email", "idn-email", "hostname", "idn-hostname", "uri", "url":
			if t == "datetime" {
				t = "date-time"
			}
			if t == "url" {
				t = "uri"
			}
			if t == "email" {
				t = "idn-email"
			}
			if t == "hostname" {
				t = "idn-hostname"
			}

			p.Format = t

		// Params with arguments.
		default:
			switch {
			case strings.HasPrefix(t, "enum: "):
				p.Type = "enum"
				t = strings.ReplaceAll(t[5:], "\n", " ")
				for _, e := range strings.Split(t, " ") {
					e = strings.TrimSpace(e)
					if e != "" {
						p.Enum = append(p.Enum, e)
					}
				}

			case strings.HasPrefix(t, "oneof: "):
				alts, err := parseCompositionTypes(t[len("oneof: "):])
				if err != nil {
					return fmt.Errorf("oneof for %#v: %v", name, err)
				}
				p.OneOf = alts

			case strings.HasPrefix(t, "anyof: "):
				alts, err := parseCompositionTypes(t[len("anyof: "):])
				if err != nil {
					return fmt.Errorf("anyof for %#v: %v", name, err)
				}
				p.AnyOf = alts

			case strings.HasPrefix(t, "default: "):
				p.Default = strings.TrimSpace(t[8:])

			case strings.HasPrefix(t, "range: "):
				rng := strings.Split(t[6:], "-")
				if len(rng) != 2 {
					return fmt.Errorf("invalid range: %#v; must be as \"min-max\"", t)
				}
				rng[0] = strings.TrimSpace(rng[0])
				rng[1] = strings.TrimSpace(rng[1])

				if rng[0] != "" {
					n, err := strconv.ParseInt(rng[0], 10, 32)
					if err != nil {
						return fmt.Errorf("could not parse range minimum: %v", err)
					}
					p.Minimum = int(n)
				}
				if rng[1] != "" {
					n, err := strconv.ParseInt(rng[1], 10, 32)
					if err != nil {
						return fmt.Errorf("could not parse range maximum: %v", err)
					}
					p.Maximum = int(n)
				}

			case strings.HasPrefix(t, "schema: "):
				p.CustomSchema = filepath.Join(filepath.Dir(fName), t[8:])
				err := readAndUnmarshalSchemaFile(p.CustomSchema, p)
				if err != nil {
					return fmt.Errorf("custom schema: %v", err)
				}
			case strings.HasPrefix(t, "field-whitelist: "):
				for _, e := range strings.Split(t[17:], " ") {
					e = strings.TrimSpace(e)
					if e != "" {
						p.FieldWhitelist = append(p.FieldWhitelist, e)
					}
				}
			default:
				return fmt.Errorf("unknown parameter property for %#v: %#v",
					name, t)
			}
		}
	}

	return nil
}

// extractGenericIdent resolves the type expression on the left-hand side of a
// generic instantiation (e.g. Foo[T] or pkg.Foo[T]) to its identifier and
// package name.
func extractGenericIdent(x ast.Expr, curPkg string) (*ast.Ident, string, error) {
	switch x := x.(type) {
	case *ast.Ident:
		return x, curPkg, nil
	case *ast.SelectorExpr:
		pkgSel, ok := x.X.(*ast.Ident)
		if !ok {
			return nil, "", fmt.Errorf("unknown generic type selector: %T", x.X)
		}
		return x.Sel, pkgSel.Name, nil
	default:
		return nil, "", fmt.Errorf("unknown generic type: %T", x)
	}
}

// Convert a struct field to JSON schema.
func fieldToSchema(
	prog *Program,
	fName, tagName string,
	ref Reference,
	f *ast.Field,
	generics map[string]string,
) (*Schema, error) {
	var p Schema

	p.Description = strings.TrimSpace(fieldDoc(f))

	var tags []string
	p.Description, tags = parseTags(p.Description)
	err := setTags(fName, ref.File, &p, tags)
	if err != nil {
		return nil, err
	}

	// Don't need to carry on if we're loading our own schema.
	if p.CustomSchema != "" {
		return &p, nil
	}

	dbg("fieldToSchema: %v", f.Names)
	return typeToSchema(prog, tagName, ref, f.Type, generics, &p)
}

// typeToSchema fills p with the schema of the type x, which is written in the
// file and package of ref. p can hold what the tags of a field set already.
func typeToSchema(
	prog *Program,
	tagName string,
	ref Reference,
	x ast.Expr,
	generics map[string]string,
	p *Schema,
) (*Schema, error) {
	pkg := ref.Package
	var name *ast.Ident

	sw := x
start:
	switch typ := sw.(type) {

	// An interface literal. A named interface type is a Reference.
	case *ast.InterfaceType:
		return p, nil

	// Pointer type; we don't really care about this for now, so just read over
	// it.
	case *ast.StarExpr:
		sw = typ.X
		goto start

	// Simple identifiers such as "string", "int", "MyType", etc.
	case *ast.Ident:

		mappedType, mappedFormat := MapType(prog, pkg+"."+typ.Name)
		if mappedType != "" {
			p.Type = JSONSchemaType(mappedType)
		}
		if generics != nil && generics[typ.Name] != "" {
			resolvedName := generics[typ.Name]
			if primitiveType := JSONSchemaType(resolvedName); isPrimitive(primitiveType) {
				// Primitive type arg (e.g. string, int): set directly.
				mappedType = "generics"
				p.Type = primitiveType
			} else if dotIdx := strings.LastIndex(resolvedName, "."); dotIdx >= 0 {
				// Cross-package type arg stored as "fullPkgPath.TypeName":
				// reconstruct as SelectorExpr and re-dispatch so that the
				// package is resolved correctly instead of falling back to the
				// generic type's own package.
				sw = &ast.SelectorExpr{
					X:   &ast.Ident{Name: resolvedName[:dotIdx]},
					Sel: &ast.Ident{Name: resolvedName[dotIdx+1:]},
				}
				goto start
			} else {
				// Non-primitive type arg: replace the type parameter ident
				// with the resolved name and let the normal canonicalType /
				// reference resolution path handle it.
				typ = &ast.Ident{Name: resolvedName}
			}
		}
		if err := fillEnumVariations(prog, p, ref.File, pkg, typ.Name); err != nil {
			return nil, err
		}
		if mappedType == "" {
			// Only check for canonicalType if this isn't mapped.
			canon, err := canonicalType(prog, ref.File, pkg, typ)
			if err != nil {
				return nil, fmt.Errorf("cannot get canonical type: %v", err)
			}
			if canon != nil && !isInterface(canon) {
				sw = canon
				goto start
			}
			p.Type = JSONSchemaType(typ.Name)
		}
		if mappedFormat != "" {
			p.Format = mappedFormat
		}

		// e.g. string, int64, etc.: don't need to look up.
		if isPrimitive(p.Type) {
			return p, nil
		}

		p.Type = ""
		name = typ

	// Anonymous struct
	case *ast.StructType:
		p.Type = "object"
		p.Properties = map[string]*Schema{}
		for _, f := range typ.Fields.List {
			propName := goutil.TagName(f, tagName)
			prop, err := fieldToSchema(prog, propName, tagName, ref, f, generics)
			if err != nil {
				return nil, fmt.Errorf("anon struct: %v", err)
			}
			if isTagRequired(f) {
				p.Required = append(p.Required, propName)
			}

			p.Properties[propName] = prop
		}

	// An expression followed by a selector, e.g. "pkg.foo"
	case *ast.SelectorExpr:
		pkgSel, ok := typ.X.(*ast.Ident)
		if !ok {
			return nil, fmt.Errorf("typ.X is not ast.Ident: %#v", typ.X)
		}

		pkg = pkgSel.Name
		name = typ.Sel

		// Try map-types with the short package alias first.
		if applyMapType(prog, p, pkg+"."+name.Name) {
			return p, nil
		}

		// Only check for canonicalType if this isn't mapped.
		canon, err := canonicalType(prog, ref.File, pkgSel.Name, typ.Sel)
		if err != nil {
			return nil, fmt.Errorf("cannot get canonical type: %v", err)
		}
		if canon != nil && !isInterface(canon) {
			// Resolve enum variations before goto start: after re-entry the
			// type name becomes the canonical primitive (e.g. "string") and
			// getEnumVariations would look for the wrong type.
			if err := fillEnumVariations(prog, p, ref.File, pkg, name.Name); err != nil {
				return nil, err
			}
			sw = canon
			goto start
		}

		// Deal with array.
		// TODO: don't do this inline but at the end. Reason it doesn't work not
		// is because we always use GetReference().
		ts, _, importPath, err := prog.types.findType(ref.File, pkg, name.Name)
		if err != nil {
			return nil, err
		}
		if !strings.HasSuffix(importPath, pkg) { // import alias
			pkg = importPath
		}

		// Retry map-types with the resolved full import path so
		// fully-qualified config keys (e.g.
		// `github.com/foo/bar/view.Date`) also match selector references.
		if applyMapType(prog, p, importPath+"."+name.Name) {
			return p, nil
		}

		if resolvType, ok := ts.Type.(*ast.ArrayType); ok {
			isEnum := p.Type == "enum"
			p.Type = "array"
			if err = resolveArray(prog, tagName, ref, pkg, p, resolvType.Elt, isEnum, generics); err != nil {
				return nil, err
			}

			return p, nil
		}

	// Maps
	case *ast.MapType:
		if err := resolveMap(prog, tagName, ref, pkg, p, typ, generics); err != nil {
			return nil, err
		}
		return p, nil

	// Array and slices.
	case *ast.ArrayType:
		isEnum := p.Type == "enum"
		p.Type = "array"

		err := resolveArray(prog, tagName, ref, pkg, p, typ.Elt, isEnum, generics)
		if err != nil {
			return nil, err
		}

		return p, nil

	// Generic types
	case *ast.IndexExpr:
		genericsIdent, genericsPkg, err := extractGenericIdent(typ.X, ref.Package)
		if err != nil {
			return nil, err
		}
		if mapped, err := genericMapTypeLookup(prog, p, genericsPkg, genericsIdent.Name, ref, typ.Index); err != nil {
			return nil, err
		} else if mapped {
			return p, nil
		}
		if err := fillGenericsSchema(prog, p, tagName, ref, genericsPkg, genericsIdent, generics, typ.Index); err != nil {
			return nil, fmt.Errorf("generic fieldToSchema: %v", err)
		}
		return p, nil

	case *ast.IndexListExpr:
		genericsIdent, genericsPkg, err := extractGenericIdent(typ.X, ref.Package)
		if err != nil {
			return nil, err
		}
		if mapped, err := genericMapTypeLookup(prog, p, genericsPkg, genericsIdent.Name, ref, typ.Indices...); err != nil {
			return nil, err
		} else if mapped {
			return p, nil
		}
		err = fillGenericsSchema(prog, p, tagName, ref, genericsPkg, genericsIdent, generics, typ.Indices...)
		if err != nil {
			return nil, fmt.Errorf("generic fieldToSchema: %v", err)
		}
		return p, nil

	default:
		return nil, fmt.Errorf("fieldToSchema: unknown type: %T", typ)
	}

	if name == nil {
		return p, nil
	}

	// Check if the type resolves to a Go primitive.
	lookup := pkg + "." + name.Name
	t, err := getTypeInfo(prog, lookup, ref.File)
	if err != nil {
		return nil, err
	}
	if t != "" {
		p.Type = t
		if isPrimitive(p.Type) {
			return p, nil
		}
	}

	nref, err := GetReference(prog, ref.Context, false, lookup, ref.File)
	if err != nil {
		return nil, err
	}

	p.Description = "" // SwaggerHub will complain if both Description and $ref are set.
	p.Reference = nref.Lookup

	return p, nil
}

// applyMapType checks if key has a map-types entry and, if so, writes the
// mapped type and optional format into p. Returns true when a mapping was found.
func applyMapType(prog *Program, p *Schema, key string) bool {
	mappedType, mappedFormat := MapType(prog, key)
	if mappedType == "" {
		return false
	}
	p.Type = JSONSchemaType(mappedType)
	if mappedFormat != "" {
		p.Format = mappedFormat
	}
	return true
}

// genericMapTypeLookup checks if a generic type has a map-types override in the
// config. It first tries the full instantiated key (e.g. "pkg.Foo[Bar]"), then
// falls back to the main type key (e.g. "pkg.Foo"). Returns true if a mapping
// was found and the schema was populated.
func genericMapTypeLookup(
	prog *Program,
	p *Schema,
	genericsPkg string,
	genericsName string,
	ref Reference,
	indices ...ast.Expr,
) (bool, error) {
	mainKey := genericsPkg + "." + genericsName

	var args []string
	for _, idx := range indices {
		arg, argPkg, err := findTypeIdent(idx, ref.Package)
		if err != nil {
			// Unresolvable type arguments are normal for partial or external
			// packages; skip the full-key lookup and fall through to the main key.
			args = nil
			break
		}
		if argPkg != ref.Package {
			args = append(args, argPkg+"."+arg.Name)
		} else {
			args = append(args, arg.Name)
		}
	}

	// Try full instantiated key first, e.g. "pkg.Foo[string, Bar]".
	if len(args) > 0 {
		fullKey := mainKey + "[" + strings.Join(args, ", ") + "]"
		if applyMapType(prog, p, fullKey) {
			return true, nil
		}
	}

	// Fall back to main type key, e.g. "pkg.Foo".
	return applyMapType(prog, p, mainKey), nil
}

// fillGenericsSchema fills the schema with the generic type information. As the
// types can be different for every generics declaration they will need to be a
// anonymous object in the schema output instead of a reusable reference.
func fillGenericsSchema(
	prog *Program,
	p *Schema,
	tagName string,
	ref Reference,
	genericsPkg string,
	genericsIdent *ast.Ident,
	generics map[string]string,
	indices ...ast.Expr,
) error {
	genericsType, genericsFilePath, resolvedPkg, err := prog.types.findType(ref.File, genericsPkg, genericsIdent.Name)
	if err != nil {
		return fmt.Errorf("cannot find generic type: %v", err)
	}
	if genericsType.TypeParams == nil {
		return fmt.Errorf("%s is not a generic type", genericsIdent.Name)
	}

	genericRef := ref
	genericRef.File = genericsFilePath
	genericRef.Package = resolvedPkg

	var genericsTemplateIDs []string
	for _, item := range genericsType.TypeParams.List {
		for _, name := range item.Names {
			genericsTemplateIDs = append(genericsTemplateIDs, name.Name)
		}
	}

	if len(indices) != len(genericsTemplateIDs) {
		return fmt.Errorf("generic type has %d template IDs, but %d arguments were provided",
			len(genericsTemplateIDs), len(indices))
	}
	outer := generics
	generics = make(map[string]string, len(indices))
	for i := 0; i < len(indices); i++ {
		arg, argPkg, err := findTypeIdent(indices[i], ref.Package)
		if err != nil {
			return fmt.Errorf("cannot find generic type argument: %v", err)
		}
		if resolved := outer[arg.Name]; argPkg == ref.Package && resolved != "" {
			generics[genericsTemplateIDs[i]] = resolved
		} else if argPkg != ref.Package {
			// Cross-package type argument: resolve the import alias to the
			// full package path so it can be looked up unambiguously later,
			// regardless of which file provides the resolution context.
			resolvedArgPkg, _, resolveErr := prog.types.resolvePackage(ref.File, argPkg)
			if resolveErr != nil {
				return fmt.Errorf("cannot resolve package %q for generic type argument: %v", argPkg, resolveErr)
			}
			generics[genericsTemplateIDs[i]] = resolvedArgPkg + "." + arg.Name
		} else {
			generics[genericsTemplateIDs[i]] = arg.Name
		}
	}

	genericsStruct, ok := genericsType.Type.(*ast.StructType)
	if !ok {
		return fmt.Errorf("generic type is not a struct: %T", genericsType.Type)
	}

	p.Type = "object"
	if p.Properties == nil {
		p.Properties = make(map[string]*Schema)
	}

	for _, field := range genericsStruct.Fields.List {
		fieldName := goutil.TagName(field, tagName)
		schema, err := fieldToSchema(prog, fieldName, tagName, genericRef, field, generics)
		if err != nil {
			return fmt.Errorf("generic fieldToSchema: %v", err)
		}
		if isTagRequired(field) {
			p.Required = append(p.Required, fieldName)
		}
		p.Properties[fieldName] = schema
	}

	return nil
}

// fillEnumVariations populates p.Enum if p.Type is "enum" and no values have
// been set yet. It is a no-op otherwise.
func fillEnumVariations(prog *Program, p *Schema, currentFile, pkgPath, typeName string) error {
	if p.Type != "enum" || len(p.Enum) != 0 {
		return nil
	}
	variations, err := getEnumVariations(prog, currentFile, pkgPath, typeName)
	if err != nil {
		return err
	}
	p.Enum = variations
	return nil
}

// Helper function to extract enum variations from a file.
func getEnumVariations(prog *Program, currentFile, pkgPath, typeName string) ([]string, error) {
	resolvedPath, pkg, err := prog.types.resolvePackage(currentFile, pkgPath)
	if err != nil {
		return nil, fmt.Errorf("could not resolve package: %v", err)
	}
	decls, err := prog.types.getDecls(pkg, resolvedPath)
	if err != nil {
		return nil, err
	}
	var variations []string
	for _, decl := range decls {
		if decl.vs == nil {
			continue
		}
		if exprToString(decl.vs.Type) != typeName {
			continue
		}
		if len(decl.vs.Names) == 0 || len(decl.vs.Values) == 0 {
			continue
		}
		// All enums variations are required to have the type as their prefix.
		if !strings.HasPrefix(exprToString(decl.vs.Names[0]), typeName) {
			continue
		}
		variations = append(variations, exprToString(decl.vs.Values[0]))
	}

	return variations, nil
}

func dropTypePointers(typ ast.Expr) ast.Expr {
	var t *ast.StarExpr
	var ok bool
	for t, ok = typ.(*ast.StarExpr); ok; t, ok = typ.(*ast.StarExpr) {
		typ = t.X
	}
	return typ
}

func findTypeIdent(typ ast.Expr, curPkg string) (*ast.Ident, string, error) {
	typ = dropTypePointers(typ)
	if i, ok := typ.(*ast.Ident); ok {
		// after droping the stars we have the ident:
		return i, curPkg, nil
	}

	se, ok := typ.(*ast.SelectorExpr)
	if !ok {
		// not ident, not a package selector expr, cannot find ident
		return nil, "", fmt.Errorf("fieldTypeIdent: cannot find ident for type: %T", typ)
	}

	pkgSel, ok := se.X.(*ast.Ident)
	if !ok {
		return nil, "", fmt.Errorf("fieldTypeIdent: SelectorExpr's typ.X is not ast.Ident: %#v", se.X)
	}
	return se.Sel, pkgSel.Name, nil
}

// resolveMap fills p with an `object` schema describing a Go map. Where we can
// identify the value type it's attached as `additionalProperties`; otherwise p
// is left as an open object (what Swagger 2 gives us in the absence of better
// information). Slice value types are handled explicitly so that e.g.
// `map[K][]T` doesn't lose its element type.
func resolveMap(
	prog *Program,
	tagName string,
	ref Reference,
	pkg string,
	p *Schema,
	typ *ast.MapType,
	generics map[string]string,
) error {
	p.Type = "object"

	switch v := dropTypePointers(typ.Value).(type) {
	case *ast.ArrayType:
		items := &Schema{Type: "array"}
		if err := resolveArray(prog, tagName, ref, pkg, items, v.Elt, false, generics); err != nil {
			return fmt.Errorf("resolveMap resolveArray: %v", err)
		}
		p.AdditionalProperties = items
		return nil
	case *ast.MapType:
		inner := &Schema{}
		if err := resolveMap(prog, tagName, ref, pkg, inner, v, generics); err != nil {
			return fmt.Errorf("resolveMap nested: %v", err)
		}
		p.AdditionalProperties = inner
		return nil
	}

	vtyp, vpkg, err := findTypeIdent(typ.Value, pkg)
	if err != nil {
		dbg("ERR FOUND MapType: %s", err.Error())
		return nil
	}
	if resolved := generics[vtyp.Name]; resolved != "" {
		if dotIdx := strings.LastIndex(resolved, "."); dotIdx >= 0 {
			vpkg, resolved = resolved[:dotIdx], resolved[dotIdx+1:]
		}
		vtyp = &ast.Ident{Name: resolved}
	}
	if isPrimitive(JSONSchemaType(vtyp.Name)) {
		if vtyp.Name != "any" {
			p.AdditionalProperties = &Schema{Type: JSONSchemaType(vtyp.Name)}
		}
		return nil
	}

	ts, _, importPath, err := prog.types.findType(ref.File, vpkg, vtyp.Name)
	if err != nil {
		dbg("ERR, Could not find additionalProperties: %s", err.Error())
		return nil
	}

	if arr, ok := ts.Type.(*ast.ArrayType); ok {
		if !strings.HasSuffix(importPath, vpkg) { // import alias
			vpkg = importPath
		}
		items := &Schema{Type: "array"}
		if err := resolveArray(prog, tagName, ref, vpkg, items, arr.Elt, false, generics); err != nil {
			return fmt.Errorf("resolveMap resolveArray: %v", err)
		}
		p.AdditionalProperties = items
		return nil
	}

	vref, err := GetReference(prog, ref.Context, false, importPath+"."+vtyp.Name, ref.File)
	if err != nil {
		dbg("ERR, Could not find additionalProperties Reference: %s", err.Error())
		return nil
	}
	p.AdditionalProperties = &Schema{Reference: vref.Lookup}
	return nil
}

func resolveArray(
	prog *Program,
	tagName string,
	ref Reference,
	pkg string,
	p *Schema,
	typ ast.Expr,
	isEnum bool,
	generics map[string]string,
) error {
	asw := typ

	var name *ast.Ident
	// importPath, when set, is the fully-qualified import path of the element
	// type; used to retry map-types lookups with the full-path key.
	var importPath string
	var elem *ast.TypeSpec

arrayStart:
	switch typ := asw.(type) {

	// Ignore *
	case *ast.StarExpr:
		asw = typ.X
		goto arrayStart

	// Simple identifier: "string", "myCustomType".
	case *ast.Ident:

		dbg("resolveArray: ident: %#v in %#v", typ.Name, pkg)

		if resolved := generics[typ.Name]; resolved != "" && resolved != typ.Name {
			if dotIdx := strings.LastIndex(resolved, "."); dotIdx >= 0 {
				asw = &ast.SelectorExpr{
					X:   &ast.Ident{Name: resolved[:dotIdx]},
					Sel: &ast.Ident{Name: resolved[dotIdx+1:]},
				}
			} else {
				asw = &ast.Ident{Name: resolved}
			}
			goto arrayStart
		}

		p.Items = &Schema{Type: JSONSchemaType(typ.Name)}

		// Generally an item is an enum rather than the array itself
		if len(p.Enum) > 0 {
			p.Items.Enum = p.Enum
			p.Enum = nil
		}

		// Map []byte to []string.
		if typ.Name == "byte" {
			p.Items = nil
			p.Type = "string"
			return nil
		}

		// Only list primitives as type.
		if isPrimitive(p.Items.Type) {
			return nil
		}

		// Rest is assumed to be a custom type, and references with $ref after
		// the switch. Resolve pkg the same way as the selector case below.
		p.Items.Type = ""
		name = typ
		if ts, _, resolved, err := prog.types.findType(ref.File, pkg, typ.Name); err == nil {
			elem, importPath = ts, resolved
		} else {
			importPath = pkg
		}

	// "pkg.foo"
	case *ast.SelectorExpr:

		dbg("resolveArray: selector: %#v -> %#v", typ.X, typ.Sel)

		pkgSel, ok := typ.X.(*ast.Ident)
		if !ok {
			return fmt.Errorf("typ.X is not ast.Ident: %#v", typ.X)
		}
		pkg = pkgSel.Name
		name = typ.Sel

		// handle import aliases
		ts, _, resolved, err := prog.types.findType(ref.File, pkg, name.Name)
		if err != nil {
			return fmt.Errorf("resolveArray: findType: %v", err)
		}
		elem, importPath = ts, resolved
		if !strings.HasSuffix(resolved, pkg) {
			pkg = resolved
		}

	case *ast.ArrayType:
		items := &Schema{Type: "array", Enum: p.Enum}
		p.Enum = nil
		p.Items = items
		return resolveArray(prog, tagName, ref, pkg, items, typ.Elt, isEnum, generics)

	case *ast.MapType:
		p.Items = &Schema{}
		return resolveMap(prog, tagName, ref, pkg, p.Items, typ, generics)

	case *ast.InterfaceType:
		p.Items = &Schema{}
		return nil

	case *ast.StructType, *ast.IndexExpr, *ast.IndexListExpr:
		elemRef := ref
		elemRef.Package = pkg
		items, err := fieldToSchema(prog, "", tagName, elemRef, &ast.Field{Type: typ}, generics)
		if err != nil {
			return err
		}
		p.Items = items
		return nil

	default:
		return fmt.Errorf("fieldToSchema: unknown array type: %T", typ)
	}

	// Honor map-types config for slice elements. Try the pkg-qualified
	// lookup first, then the fully-qualified form, so both short keys
	// like `view.Date` and fully-qualified keys match.
	lookup := pkg + "." + name.Name
	fullLookup := importPath + "." + name.Name
	for _, key := range []string{lookup, fullLookup} {
		if key == "." {
			continue
		}
		if mt, mf := MapType(prog, key); mt != "" {
			items := &Schema{Type: JSONSchemaType(mt)}
			if mf != "" {
				items.Format = mf
			}
			p.Items = items
			return nil
		}
	}

	// Check if the type resolves to a Go primitive.
	t, err := getTypeInfo(prog, lookup, ref.File)
	if err != nil {
		return err
	}
	if t != "" && isPrimitive(t) {
		if p.Items == nil {
			p.Items = &Schema{}
		}
		p.Items.Type = t
		if isEnum && len(p.Items.Enum) == 0 {
			if variations, err := getEnumVariations(prog, ref.File, pkg, name.Name); len(variations) > 0 {
				p.Items.Enum = variations
			} else if err != nil {
				return err
			}
		}
		return nil
	}

	// A named slice element, such as bars in []bars, gives an array of
	// arrays.
	if elem != nil {
		if arr, ok := elem.Type.(*ast.ArrayType); ok {
			items := &Schema{Type: "array"}
			if p.Items != nil {
				items.Enum = p.Items.Enum
			}
			p.Items = items
			return resolveArray(prog, tagName, ref, pkg, items, arr.Elt, isEnum, generics)
		}
	}

	eref, err := GetReference(prog, ref.Context, false, importPath+"."+name.Name, ref.File)
	if err != nil {
		return err
	}
	p.Items = &Schema{Reference: eref.Lookup}
	return nil
}

// parseCompositionTypes reads the space-separated type list of a {oneof: ...} or
// {anyof: ...} tag into one schema per alternative. A `[]` prefix makes an array
// of that type, so "string number []string" gives a string, a number, and an
// array of strings.
func parseCompositionTypes(list string) ([]*Schema, error) {
	fields := strings.Fields(strings.ReplaceAll(list, "\n", " "))
	if len(fields) < 2 {
		return nil, fmt.Errorf("need at least two types, got %d", len(fields))
	}

	alts := make([]*Schema, 0, len(fields))
	for _, f := range fields {
		item := strings.TrimPrefix(f, "[]")
		if !isPrimitive(item) && item != "object" {
			return nil, fmt.Errorf("unknown type %q", f)
		}

		alt := &Schema{Type: item}
		if strings.HasPrefix(f, "[]") {
			alt = &Schema{Type: "array", Items: alt}
		}
		alts = append(alts, alt)
	}
	return alts, nil
}

func isPrimitive(n string) bool {
	// "null", "boolean", "object", "array", "number", "string", "integer", "any"
	return sliceutil.Contains([]string{
		"null", "boolean", "number", "string", "integer", "any",
	}, n)
}

var kindMap = map[string]string{
	// "":     "string",
	"int":     "integer",
	"int8":    "integer",
	"int16":   "integer",
	"int32":   "integer",
	"int64":   "integer",
	"uint":    "integer",
	"uint8":   "integer",
	"uint16":  "integer",
	"uint32":  "integer",
	"uint64":  "integer",
	"float32": "number",
	"float64": "number",
	"bool":    "boolean",
	"byte":    "string",
	"rune":    "string",
	"error":   "string",
}

// JSONSchemaType gets the type name as used in JSON schema.
func JSONSchemaType(t string) string {
	if m, ok := kindMap[t]; ok {
		return m
	}
	return t
}

func getTypeInfo(prog *Program, lookup, filePath string) (string, error) {
	// TODO: REMOVE THE prog PARAM, as this function is not
	// using it anymore.
	dbg("getTypeInfo: %#v in %#v", lookup, filePath)
	name, pkg := ParseLookup(lookup, filePath)

	// Find type.
	ts, _, _, err := prog.types.findType(filePath, pkg, name)
	if err != nil {
		return "", err
	}

	// TODO: This is *ast.StructType in cases for anonymous structs.
	// fmt.Printf("%T, %v -> %v -> %#v\n", ts.Type, ts.Type, ok, ident)
	ident, ok := ts.Type.(*ast.Ident)
	if !ok {
		return "", nil
	}

	t := JSONSchemaType(ident.Name)
	return t, nil
}

// Get the canonical type.
func canonicalType(prog *Program, currentFile, pkgPath string, typ *ast.Ident) (ast.Expr, error) {
	if goutil.PredeclaredType(typ.Name) {
		return nil, nil
	}

	var ts *ast.TypeSpec
	if typ.Obj == nil {
		var err error
		ts, _, _, err = prog.types.findType(currentFile, pkgPath, typ.Name)
		if err != nil {
			return nil, err
		}
	} else {
		ts = typ.Obj.Decl.(*ast.TypeSpec)
	}

	// Don't resolve structs; we do this later.
	if _, ok := ts.Type.(*ast.StructType); ok {
		return nil, nil
	}

	return ts.Type, nil
}

func readAndUnmarshalSchemaFile(path string, target interface{}) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("could not read file %q: %v", path, err)
	}

	var f func([]byte, interface{}) error
	switch strings.ToLower(filepath.Ext(path)) {
	default:
		return fmt.Errorf("unknown file type: %q", path)
	case ".json":
		f = json.Unmarshal
	case ".yaml":
		f = yaml.Unmarshal
	}
	if err := f(data, target); err != nil {
		return fmt.Errorf("unmarshal schema: %q: %v", path, err)
	}
	return nil
}

func isInterface(x ast.Expr) bool {
	_, ok := x.(*ast.InterfaceType)
	return ok
}

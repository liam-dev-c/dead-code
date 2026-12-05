// Package model holds the language-neutral representation of declarations
// and references extracted from Java and Kotlin sources.
package model

import "strings"

type Lang int

const (
	Java Lang = iota
	Kotlin
)

func (l Lang) String() string {
	if l == Kotlin {
		return "kotlin"
	}
	return "java"
}

type Kind int

const (
	KindClass Kind = iota
	KindInterface
	KindEnum
	KindAnnotation
	KindRecord
	KindObject
	KindMethod   // method declared in a type
	KindFunction // Kotlin top-level function
	KindField    // Java field
	KindProperty // Kotlin property (member, constructor or top-level)
)

func (k Kind) String() string {
	return [...]string{"class", "interface", "enum", "annotation", "record", "object",
		"method", "function", "field", "property"}[k]
}

// IsType reports whether the declaration introduces a type.
func (k Kind) IsType() bool { return k <= KindObject }

// IsVariable reports whether the declaration is a field or property.
func (k Kind) IsVariable() bool { return k == KindField || k == KindProperty }

// Annotation is a use of an annotation on a declaration.
type Annotation struct {
	Name    string   // simple name, e.g. "GetMapping"
	Strings []string // string literal arguments
}

// Ref is a use of a name inside a declaration (or at file level).
type Ref struct {
	Name string
	Line int
}

// Decl is a declaration that can be reported as dead.
type Decl struct {
	ID          int
	Kind        Kind
	Name        string
	Owner       *Decl // enclosing type; nil for top-level declarations
	File        *File
	Line, Col   int
	Annotations []Annotation
	// ParamAnnotations are annotations on the parameters of a method
	// (e.g. CDI @Observes, which makes the method an entry point).
	ParamAnnotations []string
	Modifiers        map[string]bool
	Supertypes       []string // simple names of declared supertypes
	Params           int      // parameter count, for methods
	CtorParam        bool     // Kotlin property declared in a primary constructor

	Refs      []Ref    // names used by this declaration
	Qualified []string // dotted names used by this declaration (a.b.C)
	Strings   []string // string literals used outside annotations
	AnnStrs   []string // string literals inside annotations

	Members []*Decl // for types: directly contained declarations

	fqn string // cached FQN
}

func (d *Decl) Has(mod string) bool { return d.Modifiers[mod] }

func (d *Decl) HasAnnotation(names ...string) bool {
	for _, a := range d.Annotations {
		for _, n := range names {
			if a.Name == n {
				return true
			}
		}
	}
	return false
}

func (d *Decl) Annotation(name string) *Annotation {
	for i := range d.Annotations {
		if d.Annotations[i].Name == name {
			return &d.Annotations[i]
		}
	}
	return nil
}

// IsPrivate reports whether the declaration is visible only within its file.
func (d *Decl) IsPrivate() bool { return d.Has("private") }

// LocalName is the name qualified by enclosing types, e.g. Outer.Inner.method.
func (d *Decl) LocalName() string {
	if d.Owner == nil {
		return d.Name
	}
	return d.Owner.LocalName() + "." + d.Name
}

// FQN is the fully-qualified name, e.g. com.example.Outer.Inner.method.
// It is computed once; call it only after parsing has finished.
func (d *Decl) FQN() string {
	if d.fqn == "" {
		d.fqn = d.LocalName()
		if d.File.Package != "" {
			d.fqn = d.File.Package + "." + d.fqn
		}
	}
	return d.fqn
}

// Import is an import declaration.
type Import struct {
	Path     string // a.b.C (without .*)
	Alias    string // Kotlin "as" alias
	Wildcard bool
	Static   bool
}

// Last is the final segment of the import path.
func (i Import) Last() string {
	if j := strings.LastIndexByte(i.Path, '.'); j >= 0 {
		return i.Path[j+1:]
	}
	return i.Path
}

// File is a parsed source file.
type File struct {
	Path      string // as given on disk
	Rel       string // relative to the analysis root
	Lang      Lang
	Package   string
	Imports   []Import
	Decls     []*Decl // every declaration in the file, in source order
	TopRefs   []Ref   // references outside any reportable declaration (roots)
	TopQual   []string
	TopStr    []string
	Test      bool
	Generated bool
}

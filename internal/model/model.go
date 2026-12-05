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
	KindObject // Kotlin object declaration
	KindMethod
	KindFunction // Kotlin top-level function
	KindField    // Java field
	KindProperty // Kotlin property: member, primary-constructor or top-level
)

func (k Kind) String() string {
	return [...]string{"class", "interface", "enum", "annotation", "record", "object",
		"method", "function", "field", "property"}[k]
}

func (k Kind) IsType() bool { return k <= KindObject }

func (k Kind) IsVariable() bool { return k == KindField || k == KindProperty }

type Annotation struct {
	Name    string   // simple name: @org.x.GetMapping and @GetMapping are both "GetMapping"
	Strings []string // string literal arguments
}

// Ref is a use of a simple name. Args is the argument count when the use is a
// call, foo(a, b) giving 2, and -1 otherwise (field access, method reference,
// type name), which can denote a member of any arity.
type Ref struct {
	Name string
	Args int
}

// AcceptsArgs reports whether a call with n arguments can reach method d.
// Other declarations, and unknown counts (n < 0), always match.
func (d *Decl) AcceptsArgs(n int) bool {
	if n < 0 || (d.Kind != KindMethod && d.Kind != KindFunction) {
		return true
	}
	return n >= d.MinParams && (n <= d.Params || d.Varargs)
}

// AnnString is a string literal inside an annotation argument.
type AnnString struct {
	Annotation string // simple name of the innermost enclosing annotation
	Attribute  string // attribute the string is assigned to; "value" if unnamed
	Value      string
}

// Decl is a declaration that can be reported as dead. Constructors, enum
// constants, local declarations and members of anonymous classes are not
// Decls: their references are attributed to the enclosing Decl.
type Decl struct {
	Kind        Kind
	Name        string
	Owner       *Decl // enclosing type; nil for top-level declarations
	File        *File
	Line, Col   int
	Annotations []Annotation
	// ParamAnnotations are annotations on a method's parameters; some make
	// the method an entry point (CDI @Observes).
	ParamAnnotations []string
	Modifiers        map[string]bool
	Supertypes       []string // as written, without type arguments: Base, a.b.Iface
	// Params is the number of declared parameters; MinParams the fewest
	// arguments a call may pass (Kotlin defaults, varargs). A call with n
	// arguments can reach the method if MinParams <= n and (n <= Params or
	// Varargs).
	Params, MinParams int
	Varargs           bool
	CtorParam         bool // Kotlin property declared in a primary constructor

	Refs      []Ref
	Qualified []string // dotted names used by this declaration, e.g. a.b.C
	Strings   []string // string literals outside annotations
	AnnStrs   []AnnString

	Members []*Decl // for types: directly contained declarations

	fqn string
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

// IsPrivate approximates private visibility as file scope, which is exact
// for Kotlin top-level declarations and close enough for class members.
func (d *Decl) IsPrivate() bool { return d.Has("private") }

// LocalName is the name qualified by enclosing types, e.g. Outer.Inner.method.
func (d *Decl) LocalName() string {
	if d.Owner == nil {
		return d.Name
	}
	return d.Owner.LocalName() + "." + d.Name
}

// FQN is the fully-qualified name. It is cached on first use, so it must not
// be called before parsing has set the file's package.
func (d *Decl) FQN() string {
	if d.fqn == "" {
		d.fqn = d.LocalName()
		if d.File.Package != "" {
			d.fqn = d.File.Package + "." + d.fqn
		}
	}
	return d.fqn
}

type Import struct {
	Path     string // a.b.C; without the trailing .* for wildcard imports
	Alias    string // Kotlin `import a.b.C as D`
	Wildcard bool
	Static   bool // Java `import static`
}

func (i Import) Last() string { return LastSegment(i.Path) }

// LastSegment returns the part of a dotted name after the last dot.
func LastSegment(s string) string {
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		return s[i+1:]
	}
	return s
}

type File struct {
	Path    string
	Rel     string // relative to the analysis root, with forward slashes
	Lang    Lang
	Package string
	Imports []Import
	Decls   []*Decl // every declaration in the file, in source order
	// TopRefs, TopQual and TopStr are uses outside any Decl (file
	// annotations, Kotlin type aliases). They are treated as roots.
	TopRefs   []Ref
	TopQual   []string
	TopStr    []string
	Test      bool
	Generated bool
}

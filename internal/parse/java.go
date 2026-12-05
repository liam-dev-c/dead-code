package parse

import (
	"strings"

	sitter "github.com/smacker/go-tree-sitter"

	"github.com/liam-dev-c/dead-code/internal/model"
)

var javaTypeKinds = map[string]model.Kind{
	"class_declaration":           model.KindClass,
	"interface_declaration":       model.KindInterface,
	"enum_declaration":            model.KindEnum,
	"record_declaration":          model.KindRecord,
	"annotation_type_declaration": model.KindAnnotation,
}

// Nodes whose "name" field declares a new (local) name rather than using one.
var javaDeclaringParents = map[string]bool{
	"formal_parameter": true, "catch_formal_parameter": true, "spread_parameter": true,
	"variable_declarator": true, "enhanced_for_statement": true, "resource": true,
	"class_declaration": true, "interface_declaration": true, "enum_declaration": true,
	"record_declaration": true, "annotation_type_declaration": true,
	"method_declaration": true, "constructor_declaration": true,
	"compact_constructor_declaration": true, "enum_constant": true,
	"annotation_type_element_declaration": true, "type_parameter": true,
}

func (w *walker) java(n *sitter.Node, c ctx) {
	switch t := n.Type(); t {
	case "line_comment", "block_comment":
		return
	case "package_declaration":
		if id := firstChildOfType(n, "scoped_identifier", "identifier"); id != nil {
			w.f.Package = w.text(id)
		}
		return
	case "import_declaration":
		w.javaImport(n)
		return
	case "class_declaration", "interface_declaration", "enum_declaration",
		"record_declaration", "annotation_type_declaration":
		if c.inBody {
			w.javaChildren(n, c) // local or anonymous: references only
			return
		}
		w.javaType(n, javaTypeKinds[t], c)
		return
	case "method_declaration":
		if c.inBody || c.owner == nil {
			w.javaChildren(n, c)
			return
		}
		w.javaMethod(n, c)
		return
	case "constructor_declaration", "compact_constructor_declaration":
		// Constructors run when the type is instantiated: attribute to the type.
		if c.owner != nil {
			c.target = c.owner
			if mods := firstChildOfType(n, "modifiers"); mods != nil {
				c.owner.Annotations = append(c.owner.Annotations, w.javaModifiers(mods, c, nil)...)
			}
		}
		c.inBody = true
		w.javaChildren(n, c)
		return
	case "field_declaration", "constant_declaration":
		if c.inBody || c.owner == nil {
			w.javaChildren(n, c)
			return
		}
		w.javaField(n, c)
		return
	case "static_initializer", "enum_constant", "annotation_type_element_declaration":
		if c.owner != nil {
			c.target = c.owner
		}
		c.inBody = true
		w.javaChildren(n, c)
		return
	case "block":
		if p := n.Parent(); p != nil && p.Type() == "class_body" && c.owner != nil {
			c.target = c.owner // instance initializer
		}
		c.inBody = true
		w.javaChildren(n, c)
		return
	case "identifier", "type_identifier":
		w.addRef(c, w.text(n), -1)
		return
	case "scoped_identifier", "scoped_type_identifier", "field_access":
		w.addQual(c, n)
	case "string_literal", "text_block":
		w.addStr(c, w.javaString(n))
		return
	case "marker_annotation", "annotation":
		w.javaAnnotation(n, c) // on a parameter, a type use, or nested in an annotation
		return
	case "method_invocation":
		for i, ch := range children(n) {
			if n.FieldNameForChild(i) == "name" {
				w.addRef(c, w.text(ch), namedChildCount(n.ChildByFieldName("arguments")))
				continue
			}
			w.java(ch, c)
		}
		return
	case "element_value_pair":
		if key := n.ChildByFieldName("key"); key != nil && c.inAnn {
			c.annAttr = w.text(key)
		}
		if v := n.ChildByFieldName("value"); v != nil {
			w.java(v, c)
		}
		return
	case "lambda_expression":
		// Single untyped parameter: `x -> ...` declares x.
		for i, ch := range children(n) {
			if n.FieldNameForChild(i) == "parameters" && (ch.Type() == "identifier" || ch.Type() == "inferred_parameters") {
				continue
			}
			w.java(ch, c)
		}
		return
	}
	w.javaChildren(n, c)
}

func (w *walker) javaChildren(n *sitter.Node, c ctx) {
	declaring := javaDeclaringParents[n.Type()]
	for i := 0; i < int(n.ChildCount()); i++ {
		if declaring && n.FieldNameForChild(i) == "name" {
			continue
		}
		w.java(n.Child(i), c)
	}
}

func (w *walker) javaString(n *sitter.Node) string {
	var sb strings.Builder
	for _, ch := range children(n) {
		if ch.Type() == "string_fragment" || ch.Type() == "multiline_string_fragment" {
			sb.WriteString(w.text(ch))
		}
	}
	return sb.String()
}

func (w *walker) javaImport(n *sitter.Node) {
	imp := model.Import{}
	for _, ch := range children(n) {
		switch ch.Type() {
		case "static":
			imp.Static = true
		case "scoped_identifier", "identifier":
			imp.Path = w.text(ch)
		case "asterisk":
			imp.Wildcard = true
		}
	}
	w.f.Imports = append(w.f.Imports, imp)
}

// javaModifiers records keyword modifiers on d (if non-nil) and returns the
// annotations, whose names and arguments are walked as references of c.target.
func (w *walker) javaModifiers(mods *sitter.Node, c ctx, d *model.Decl) []model.Annotation {
	var anns []model.Annotation
	for _, ch := range children(mods) {
		switch ch.Type() {
		case "marker_annotation", "annotation":
			anns = append(anns, w.javaAnnotation(ch, c))
		default:
			if d != nil {
				d.Modifiers[w.text(ch)] = true
			}
		}
	}
	return anns
}

func (w *walker) javaAnnotation(n *sitter.Node, c ctx) model.Annotation {
	a := model.Annotation{}
	if name := n.ChildByFieldName("name"); name != nil {
		a.Name = model.LastSegment(w.text(name))
	}
	if args := n.ChildByFieldName("arguments"); args != nil {
		a.Strings = w.collectStrings(args, w.javaString, "string_literal", "text_block")
	}
	c.inAnn, c.annName, c.annAttr = true, a.Name, "value"
	w.javaChildren(n, c)
	return a
}

func (w *walker) collectStrings(n *sitter.Node, conv func(*sitter.Node) string, types ...string) []string {
	var out []string
	var rec func(*sitter.Node)
	rec = func(n *sitter.Node) {
		for _, t := range types {
			if n.Type() == t {
				out = append(out, conv(n))
				return
			}
		}
		for i := 0; i < int(n.ChildCount()); i++ {
			rec(n.Child(i))
		}
	}
	rec(n)
	return out
}

func (w *walker) javaType(n *sitter.Node, kind model.Kind, c ctx) {
	name := n.ChildByFieldName("name")
	if name == nil {
		w.javaChildren(n, c)
		return
	}
	d := w.newDecl(kind, w.text(name), name, c)
	c.target, c.owner = d, d
	if kind == model.KindInterface || kind == model.KindAnnotation {
		d.Modifiers["abstract"] = true
	}
	if o := d.Owner; o != nil && (o.Kind == model.KindInterface || o.Kind == model.KindAnnotation) {
		// Types nested in interfaces are implicitly public and static.
		d.Modifiers["static"] = true
		d.Modifiers["public"] = true
	}
	for i, ch := range children(n) {
		switch {
		case ch.Type() == "modifiers":
			d.Annotations = append(d.Annotations, w.javaModifiers(ch, c, d)...)
		case n.FieldNameForChild(i) == "name":
		case ch.Type() == "superclass" || ch.Type() == "super_interfaces" || ch.Type() == "extends_interfaces":
			d.Supertypes = append(d.Supertypes, w.javaTypeNames(ch)...)
			w.java(ch, c)
		case n.FieldNameForChild(i) == "body":
			w.java(ch, c)
		default:
			// type parameters, record components, permits: references
			w.java(ch, c)
		}
	}
}

// javaTypeNames returns the types listed under n without type arguments:
// `extends Base<T> implements a.b.I, J` gives Base, a.b.I, J.
func (w *walker) javaTypeNames(n *sitter.Node) []string {
	var out []string
	var rec func(*sitter.Node)
	rec = func(n *sitter.Node) {
		switch n.Type() {
		case "type_identifier":
			out = append(out, w.text(n))
			return
		case "scoped_type_identifier":
			// Keep the qualifier: `implements jakarta.x.Trigger` must not
			// resolve to an unrelated repository type named Trigger.
			out = append(out, strings.Join(strings.Fields(w.text(n)), ""))
			return
		case "generic_type":
			if base := firstChildOfType(n, "type_identifier", "scoped_type_identifier"); base != nil {
				rec(base)
			}
			return
		}
		for i := 0; i < int(n.ChildCount()); i++ {
			rec(n.Child(i))
		}
	}
	rec(n)
	return out
}

func (w *walker) javaMethod(n *sitter.Node, c ctx) {
	name := n.ChildByFieldName("name")
	d := w.newDecl(model.KindMethod, w.text(name), name, c)
	c.target = d
	for i, ch := range children(n) {
		switch {
		case ch.Type() == "modifiers":
			d.Annotations = append(d.Annotations, w.javaModifiers(ch, c, d)...)
		case n.FieldNameForChild(i) == "name":
		case ch.Type() == "formal_parameters":
			if ch.HasError() {
				// Syntax the grammar does not know, such as String @Nullable ...
				// args: the count is unreliable, so accept any number of arguments.
				d.Varargs = true
			}
			for _, p := range children(ch) {
				if p.Type() == "formal_parameter" || p.Type() == "spread_parameter" {
					d.Params++
					if p.Type() == "spread_parameter" {
						d.Varargs = true
					} else {
						d.MinParams++
					}
					if mods := firstChildOfType(p, "modifiers"); mods != nil {
						for _, a := range w.javaModifiers(mods, c, nil) {
							d.ParamAnnotations = append(d.ParamAnnotations, a.Name)
						}
					}
				}
				if p.Type() != "receiver_parameter" {
					w.javaParam(p, c)
				}
			}
		case ch.Type() == "block":
			bc := c
			bc.inBody = true
			w.javaChildren(ch, bc)
		default:
			w.java(ch, c)
		}
	}
	// Interface methods are public unless declared private (Java 9+).
	if c.owner.Kind == model.KindInterface && !d.Has("private") {
		d.Modifiers["public"] = true
	}
}

// javaParam walks a parameter's type, skipping its modifiers (already handled).
func (w *walker) javaParam(p *sitter.Node, c ctx) {
	for i, ch := range children(p) {
		if ch.Type() == "modifiers" || p.FieldNameForChild(i) == "name" {
			continue
		}
		w.java(ch, c)
	}
}

func (w *walker) javaField(n *sitter.Node, c ctx) {
	owner := c.owner
	var decls []*model.Decl
	for i, ch := range children(n) {
		if n.FieldNameForChild(i) == "declarator" {
			if name := ch.ChildByFieldName("name"); name != nil {
				decls = append(decls, w.newDecl(model.KindField, w.text(name), name, c))
			}
		}
	}
	if len(decls) == 0 {
		return
	}
	first := decls[0]
	tc := c
	tc.target = first
	for i, ch := range children(n) {
		switch {
		case ch.Type() == "modifiers":
			first.Annotations = w.javaModifiers(ch, tc, first)
		case n.FieldNameForChild(i) == "type":
			w.java(ch, tc)
		case n.FieldNameForChild(i) == "declarator":
			// The initializer runs when the type is initialised, whether or not
			// the field is ever read: attribute it to the owner.
			if v := ch.ChildByFieldName("value"); v != nil {
				vc := c
				vc.target, vc.inBody = owner, true
				w.java(v, vc)
			}
		}
	}
	if owner.Kind == model.KindInterface || owner.Kind == model.KindAnnotation {
		// Interface fields are implicitly public static final.
		first.Modifiers["static"] = true
		first.Modifiers["public"] = true
	}
	for _, d := range decls[1:] {
		d.Annotations = first.Annotations
		d.Modifiers = first.Modifiers
		d.Refs = first.Refs
		d.Qualified = first.Qualified
		d.AnnStrs = first.AnnStrs
	}
}

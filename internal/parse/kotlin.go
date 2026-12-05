package parse

import (
	"strings"

	sitter "github.com/smacker/go-tree-sitter"

	"github.com/liam-dev-c/dead-code/internal/model"
)

// Nodes whose first identifier child declares a (local) name.
var kotlinDeclaringParents = map[string]bool{
	"parameter": true, "class_parameter": true, "variable_declaration": true,
	"enum_entry": true, "type_parameter": true, "catch_block": true,
	"function_declaration": true, "class_declaration": true, "object_declaration": true,
	"type_alias": true, "companion_object": true, "parameter_with_optional_type": true,
}

func (w *walker) kotlin(n *sitter.Node, c ctx) {
	switch t := n.Type(); t {
	case "comment", "line_comment", "multiline_comment", "shebang_line", "label", "use_site_target":
		return
	case "package_header":
		if id := firstChildOfType(n, "identifier"); id != nil {
			w.f.Package = strings.Join(strings.Fields(w.text(id)), "")
		}
		return
	case "import_header":
		w.kotlinImport(n)
		return
	case "file_annotation":
		c.inAnn = true
	case "class_declaration", "object_declaration":
		if c.inBody {
			w.kotlinChildren(n, c)
			return
		}
		w.kotlinType(n, c)
		return
	case "companion_object":
		// Companion members behave like static members of the enclosing type.
		for _, ch := range children(n) {
			switch ch.Type() {
			case "modifiers":
				if c.owner != nil {
					c.owner.Annotations = append(c.owner.Annotations, w.kotlinModifiers(ch, c, nil)...)
				}
			case "class_body":
				bc := c
				bc.companion = true
				w.kotlin(ch, bc)
			case "type_identifier":
			default:
				w.kotlin(ch, c)
			}
		}
		return
	case "function_declaration":
		if c.inBody {
			w.kotlinChildren(n, c)
			return
		}
		w.kotlinFunction(n, c)
		return
	case "property_declaration":
		if c.inBody {
			w.kotlinChildren(n, c)
			return
		}
		w.kotlinProperty(n, c)
		return
	case "anonymous_initializer", "secondary_constructor", "enum_entry":
		if c.owner != nil {
			c.target = c.owner
			if mods := firstChildOfType(n, "modifiers"); mods != nil && t == "secondary_constructor" {
				c.owner.Annotations = append(c.owner.Annotations, w.kotlinModifiers(mods, c, nil)...)
			}
		}
		c.inBody = true
	case "type_alias":
		c.target = nil // type aliases are treated as roots
	case "simple_identifier", "type_identifier":
		w.addRef(c, w.text(n), -1)
		return
	case "navigation_expression", "user_type":
		w.addQual(c, n)
	case "string_literal", "line_string_literal", "multi_line_string_literal":
		var sb strings.Builder
		for _, ch := range children(n) {
			if ch.Type() == "string_content" {
				sb.WriteString(w.text(ch))
			} else {
				w.kotlin(ch, c) // interpolations
			}
		}
		w.addStr(c, sb.String())
		return
	case "annotation":
		w.kotlinAnnotation(n, c) // on a parameter or nested in an annotation
		return
	case "call_expression":
		w.kotlinCall(n, 0, c)
		return
	case "value_argument":
		// Named argument `name = value`: inside an annotation, name is the
		// attribute; elsewhere it is a parameter name and still a reference.
		if ch := children(n); c.inAnn && len(ch) > 2 && ch[0].Type() == "simple_identifier" && ch[1].Type() == "=" {
			c.annAttr = w.text(ch[0])
			for _, v := range ch[2:] {
				w.kotlin(v, c)
			}
			return
		}
	}
	w.kotlinChildren(n, c)
}

func (w *walker) kotlinChildren(n *sitter.Node, c ctx) {
	skipFirstName := kotlinDeclaringParents[n.Type()]
	for _, ch := range children(n) {
		if skipFirstName && (ch.Type() == "simple_identifier" || ch.Type() == "type_identifier") {
			skipFirstName = false
			continue
		}
		w.kotlin(ch, c)
	}
}

// kotlinCall records the callee of a call with its argument count. A trailing
// lambda after parentheses, f(1) { ... }, parses as a second call wrapped around
// f(1); extra carries the lambda down to the call it belongs to.
func (w *walker) kotlinCall(n *sitter.Node, extra int, c ctx) {
	ch := children(n)
	if len(ch) != 2 || ch[1].Type() != "call_suffix" {
		w.kotlinChildren(n, c)
		return
	}
	callee, suffix := ch[0], ch[1]
	valueArgs := firstChildOfType(suffix, "value_arguments")
	lambda := firstChildOfType(suffix, "annotated_lambda") != nil
	if callee.Type() == "call_expression" && valueArgs == nil && lambda {
		w.kotlinCall(callee, extra+1, c)
		w.kotlinChildren(suffix, c)
		return
	}
	args := extra
	if valueArgs != nil {
		args += len(childrenOfType(valueArgs, "value_argument"))
	}
	if lambda {
		args++
	}
	switch callee.Type() {
	case "simple_identifier":
		w.addRef(c, w.text(callee), args)
	case "navigation_expression":
		parts := children(callee)
		last := parts[len(parts)-1]
		id := firstChildOfType(last, "simple_identifier")
		if last.Type() != "navigation_suffix" || id == nil {
			w.kotlin(callee, c)
			break
		}
		w.addQual(c, callee)
		for _, p := range parts[:len(parts)-1] {
			w.kotlin(p, c)
		}
		w.addRef(c, w.text(id), args)
	default:
		w.kotlin(callee, c)
	}
	w.kotlinChildren(suffix, c)
}

func (w *walker) kotlinImport(n *sitter.Node) {
	imp := model.Import{}
	for _, ch := range children(n) {
		switch ch.Type() {
		case "identifier":
			imp.Path = strings.Join(strings.Fields(w.text(ch)), "")
		case "wildcard_import":
			imp.Wildcard = true
		case "import_alias":
			if id := firstChildOfType(ch, "type_identifier", "simple_identifier"); id != nil {
				imp.Alias = w.text(id)
			}
		}
	}
	w.f.Imports = append(w.f.Imports, imp)
}

// kotlinModifiers records keyword modifiers on d (if non-nil) and returns the
// annotations, whose names and arguments are walked as references of c.target.
func (w *walker) kotlinModifiers(mods *sitter.Node, c ctx, d *model.Decl) []model.Annotation {
	var anns []model.Annotation
	for _, ch := range children(mods) {
		if ch.Type() == "annotation" {
			anns = append(anns, w.kotlinAnnotation(ch, c))
			continue
		}
		if d != nil {
			for _, kw := range strings.Fields(w.text(ch)) {
				d.Modifiers[kw] = true
			}
		}
	}
	return anns
}

func (w *walker) kotlinAnnotation(n *sitter.Node, c ctx) model.Annotation {
	a := model.Annotation{}
	ut := firstChildOfType(n, "user_type")
	if ut == nil {
		if ci := firstChildOfType(n, "constructor_invocation"); ci != nil {
			ut = firstChildOfType(ci, "user_type")
			if args := firstChildOfType(ci, "value_arguments"); args != nil {
				a.Strings = w.collectStrings(args, w.kotlinString, "string_literal", "line_string_literal", "multi_line_string_literal")
			}
		}
	}
	if ut != nil {
		a.Name = w.userTypeName(ut)
	}
	c.inAnn, c.annName, c.annAttr = true, a.Name, "value"
	w.kotlinChildren(n, c)
	return a
}

func (w *walker) kotlinString(n *sitter.Node) string {
	var sb strings.Builder
	for _, ch := range children(n) {
		if ch.Type() == "string_content" {
			sb.WriteString(w.text(ch))
		}
	}
	return sb.String()
}

// userTypeName returns the simple name of a user_type: a.b.Foo<T> -> Foo.
func (w *walker) userTypeName(ut *sitter.Node) string {
	name := ""
	for _, ch := range children(ut) {
		if ch.Type() == "type_identifier" {
			name = w.text(ch)
		}
	}
	return name
}

func (w *walker) kotlinType(n *sitter.Node, c ctx) {
	name := firstChildOfType(n, "type_identifier")
	if name == nil {
		w.kotlinChildren(n, c)
		return
	}
	kind := model.KindClass
	if n.Type() == "object_declaration" {
		kind = model.KindObject
	}
	for _, ch := range children(n) {
		switch ch.Type() {
		case "interface":
			kind = model.KindInterface
		case "enum":
			kind = model.KindEnum
		}
	}
	d := w.newDecl(kind, w.text(name), name, c)
	if c.owner != nil && !(c.owner.Kind == model.KindObject) && kind != model.KindObject {
		d.Modifiers["static"] = true // Kotlin nested classes are static unless `inner`
	}
	c.owner, c.target, c.companion = d, d, false
	for _, ch := range children(n) {
		switch ch.Type() {
		case "modifiers":
			d.Annotations = append(d.Annotations, w.kotlinModifiers(ch, c, d)...)
			if d.Has("annotation") {
				d.Kind = model.KindAnnotation
			}
			if d.Has("inner") {
				delete(d.Modifiers, "static")
			}
		case "type_identifier":
			if ch == name {
				continue
			}
			w.kotlin(ch, c)
		case "primary_constructor":
			w.kotlinPrimaryConstructor(ch, c)
		case "delegation_specifier":
			if ut := findFirst(ch, "user_type"); ut != nil {
				var parts []string
				for _, p := range children(ut) {
					if p.Type() == "type_identifier" {
						parts = append(parts, w.text(p))
					}
				}
				d.Supertypes = append(d.Supertypes, strings.Join(parts, "."))
			}
			w.kotlin(ch, c)
		default:
			w.kotlin(ch, c)
		}
	}
	if kind == model.KindInterface {
		d.Modifiers["abstract"] = true
	}
}

func findFirst(n *sitter.Node, typ string) *sitter.Node {
	if n.Type() == typ {
		return n
	}
	for i := 0; i < int(n.ChildCount()); i++ {
		if f := findFirst(n.Child(i), typ); f != nil {
			return f
		}
	}
	return nil
}

func (w *walker) kotlinPrimaryConstructor(n *sitter.Node, c ctx) {
	owner := c.owner
	for _, ch := range children(n) {
		switch ch.Type() {
		case "modifiers":
			owner.Annotations = append(owner.Annotations, w.kotlinModifiers(ch, c, nil)...)
		case "class_parameter":
			if firstChildOfType(ch, "binding_pattern_kind") == nil {
				// Plain constructor parameter: its type and default belong to the class.
				w.kotlinChildren(ch, c)
				continue
			}
			name := firstChildOfType(ch, "simple_identifier")
			if name == nil {
				continue
			}
			pc := c
			pc.owner = owner
			d := w.newDecl(model.KindProperty, w.text(name), name, pc)
			d.CtorParam = true
			pc.target = d
			afterEq := false
			for _, pch := range children(ch) {
				switch {
				case pch.Type() == "modifiers":
					d.Annotations = w.kotlinModifiers(pch, pc, d)
				case pch == name:
				case pch.Type() == "binding_pattern_kind":
					d.Modifiers[w.text(pch)] = true
				case pch.Type() == "=":
					afterEq = true
				case afterEq:
					// default values are evaluated on construction
					w.kotlin(pch, ctx{owner: owner, target: owner, inBody: true})
				default:
					w.kotlin(pch, pc)
				}
			}
		default:
			w.kotlin(ch, c)
		}
	}
}

func (w *walker) kotlinFunction(n *sitter.Node, c ctx) {
	name := firstChildOfType(n, "simple_identifier")
	if name == nil {
		w.kotlinChildren(n, c)
		return
	}
	kind := model.KindMethod
	if c.owner == nil {
		kind = model.KindFunction
	}
	d := w.newDecl(kind, w.text(name), name, c)
	if c.companion {
		d.Modifiers["static"] = true
	}
	if c.owner != nil && c.owner.Kind == model.KindObject {
		d.Modifiers["static"] = true
	}
	c.target = d
	for _, ch := range children(n) {
		switch {
		case ch == name:
		case ch.Type() == "modifiers":
			d.Annotations = append(d.Annotations, w.kotlinModifiers(ch, c, d)...)
		case ch.Type() == "function_value_parameters":
			// Children are [parameter_modifiers] parameter [= default], ...
			if ch.HasError() {
				d.Varargs = true // unreliable count: accept any number of arguments
			}
			vararg, required := false, false
			for _, p := range children(ch) {
				switch p.Type() {
				case "parameter_modifiers":
					for _, a := range children(p) {
						switch {
						case a.Type() == "annotation":
							d.ParamAnnotations = append(d.ParamAnnotations, w.kotlinAnnotation(a, c).Name)
						case w.text(a) == "vararg":
							vararg = true
						}
					}
					continue
				case "parameter":
					d.Params++
					if vararg {
						d.Varargs = true
					} else {
						d.MinParams++
						required = true
					}
					vararg = false
				case "=":
					if required {
						d.MinParams-- // the preceding parameter has a default
						required = false
					}
				}
				w.kotlin(p, c)
			}
		case ch.Type() == "function_body":
			bc := c
			bc.inBody = true
			w.kotlin(ch, bc)
		default:
			w.kotlin(ch, c)
		}
	}
}

func (w *walker) kotlinProperty(n *sitter.Node, c ctx) {
	vd := firstChildOfType(n, "variable_declaration")
	var name *sitter.Node
	if vd != nil {
		name = firstChildOfType(vd, "simple_identifier")
	}
	if name == nil {
		w.kotlinChildren(n, c) // destructuring declarations etc.
		return
	}
	d := w.newDecl(model.KindProperty, w.text(name), name, c)
	if c.companion || (c.owner != nil && c.owner.Kind == model.KindObject) {
		d.Modifiers["static"] = true
	}
	pc := c
	pc.target = d
	// Initialisers and delegates run when the owner is initialised. Top-level
	// properties belong to a file facade, so attribute them to the property.
	initTarget := c.owner
	if initTarget == nil {
		initTarget = d
	}
	afterEq := false
	for _, ch := range children(n) {
		switch {
		case ch.Type() == "modifiers":
			d.Annotations = append(d.Annotations, w.kotlinModifiers(ch, pc, d)...)
		case ch.Type() == "binding_pattern_kind":
			d.Modifiers[w.text(ch)] = true
		case ch == vd:
			w.kotlinChildren(vd, pc)
		case ch.Type() == "=":
			afterEq = true
		case ch.Type() == "property_delegate" || afterEq && ch.Type() != "getter" && ch.Type() != "setter":
			w.kotlin(ch, ctx{owner: c.owner, target: initTarget, inBody: true})
		case ch.Type() == "getter" || ch.Type() == "setter":
			bc := pc
			bc.inBody = true
			w.kotlin(ch, bc)
		default:
			w.kotlin(ch, pc)
		}
	}
}

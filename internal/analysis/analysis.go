// Package analysis computes which declarations are reachable from the
// program's roots and reports the rest as dead.
//
// The approach follows golang.org/x/tools/cmd/deadcode: start from roots
// (main functions, framework entry points, names mentioned in resource files)
// and repeatedly add whatever live code references. Without full type
// resolution, method calls are resolved by name in the spirit of Rapid Type
// Analysis: a call to `foo` reaches every member named `foo` whose owning type
// is itself live. A member of a type that is never reached cannot be live.
//
// The analysis is designed to err on the side of keeping code alive: a
// reported declaration should be safe to delete, modulo reflection that no
// rule describes (see Confidence).
package analysis

import (
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/liam-dev-c/dead-code/internal/model"
	"github.com/liam-dev-c/dead-code/internal/parse"
	"github.com/liam-dev-c/dead-code/internal/rules"
)

type Options struct {
	Rules *rules.Rules
	// Library treats the public API (public/protected Java, non-private,
	// non-internal Kotlin) of non-test code as roots.
	Library bool
	// Keep matches fully-qualified names of declarations to treat as roots.
	Keep *regexp.Regexp
	// Tests: test sources were loaded; test classes are roots.
	Tests bool
}

// Reason explains why a declaration is live.
type Reason struct {
	Kind   string      // root, ref, member, override, resource, string, ...
	From   *model.Decl // the live declaration that caused this one to be live
	Detail string
}

type Confidence int

const (
	High Confidence = iota
	Medium
	Low
)

func (c Confidence) String() string { return [...]string{"high", "medium", "low"}[c] }

func ParseConfidence(s string) (Confidence, bool) {
	switch s {
	case "high":
		return High, true
	case "medium":
		return Medium, true
	case "low":
		return Low, true
	}
	return 0, false
}

type Finding struct {
	Decl       *model.Decl
	Confidence Confidence
	Note       string
}

type Result struct {
	Decls    []*model.Decl
	Live     map[*model.Decl]Reason
	Findings []Finding // sorted by file, then position
}

type aliasEntry struct {
	decl       *model.Decl
	kotlinOnly bool // only a Kotlin reference can use this alias (Java getter as property)
}

type analyzer struct {
	opts  Options
	r     *rules.Rules
	files []*model.File
	res   *parse.Result

	decls       []*model.Decl
	typesByName map[string][]*model.Decl
	typesByFQN  map[string]*model.Decl
	topByFQN    map[string][]*model.Decl // Kotlin top-level members: pkg.name and pkg.FileKt.name
	alias       map[string][]aliasEntry  // member reference name -> members it may denote
	inRepoAnns  map[string]bool
	importAlias map[*model.File]map[string]model.Import

	live      map[*model.Decl]Reason
	queue     []*model.Decl
	refNames  map[string]*model.Decl // member names referenced from live Java/Kotlin code
	ktNames   map[string]*model.Decl // ... from live Kotlin code
	fileNames map[*model.File]map[string]*model.Decl

	extMemo  map[*model.Decl]int // 0 unknown, 1 visiting, 2 no, 3 yes
	repoMemo map[*model.Decl]int
}

// Run analyses the parsed repository.
func Run(res *parse.Result, opts Options) *Result {
	if opts.Rules == nil {
		opts.Rules = rules.Default()
	}
	a := &analyzer{
		opts: opts, r: opts.Rules, files: res.Files, res: res,
		typesByName: map[string][]*model.Decl{}, typesByFQN: map[string]*model.Decl{},
		topByFQN: map[string][]*model.Decl{}, alias: map[string][]aliasEntry{},
		inRepoAnns: map[string]bool{}, importAlias: map[*model.File]map[string]model.Import{},
		live: map[*model.Decl]Reason{}, refNames: map[string]*model.Decl{},
		ktNames: map[string]*model.Decl{}, fileNames: map[*model.File]map[string]*model.Decl{},
		extMemo: map[*model.Decl]int{}, repoMemo: map[*model.Decl]int{},
	}
	a.index()
	a.metaAnnotations()
	a.roots()
	for len(a.queue) > 0 {
		d := a.queue[0]
		a.queue = a.queue[1:]
		a.process(d)
	}
	return &Result{Decls: a.decls, Live: a.live, Findings: a.findings()}
}

// ---------------------------------------------------------------------------
// Indexing

func (a *analyzer) index() {
	for _, f := range a.files {
		for _, imp := range f.Imports {
			if imp.Alias != "" {
				if a.importAlias[f] == nil {
					a.importAlias[f] = map[string]model.Import{}
				}
				a.importAlias[f][imp.Alias] = imp
			}
		}
		for _, d := range f.Decls {
			d.ID = len(a.decls)
			a.decls = append(a.decls, d)
			if d.Kind.IsType() {
				a.typesByName[d.Name] = append(a.typesByName[d.Name], d)
				a.typesByFQN[d.FQN()] = d
				if d.Kind == model.KindAnnotation {
					a.inRepoAnns[d.Name] = true
				}
				continue
			}
			for _, e := range memberAliases(d) {
				a.alias[e.name] = append(a.alias[e.name], aliasEntry{d, e.kotlinOnly})
			}
			if d.Owner == nil {
				a.topByFQN[d.FQN()] = append(a.topByFQN[d.FQN()], d)
				base := strings.TrimSuffix(fileBase(f.Rel), ".kt")
				q := capitalize(base) + "Kt." + d.Name
				if f.Package != "" {
					q = f.Package + "." + q
				}
				a.topByFQN[q] = append(a.topByFQN[q], d)
			}
		}
	}
}

func fileBase(rel string) string {
	if i := strings.LastIndexByte(rel, '/'); i >= 0 {
		return rel[i+1:]
	}
	return rel
}

type alias struct {
	name       string
	kotlinOnly bool
}

// memberAliases lists the reference names that may denote member d.
//
//   - fields/properties: the name, plus bean accessors that Lombok, Kotlin or
//     a hand-written getter expose (getX/isX/setX/withX), and Lombok
//     @Singular builder methods.
//   - getX/isX/setX methods: also the property name x, but only from Kotlin,
//     which exposes Java getters as synthetic properties.
func memberAliases(d *model.Decl) []alias {
	out := []alias{{d.Name, false}}
	if d.Kind.IsVariable() {
		c := capitalize(d.Name)
		out = append(out, alias{"get" + c, false}, alias{"set" + c, false},
			alias{"is" + c, false}, alias{"with" + c, false})
		if rest, ok := strings.CutPrefix(d.Name, "is"); ok && rest != "" && unicode.IsUpper(rune(rest[0])) {
			out = append(out, alias{"set" + rest, false}, alias{"get" + rest, false})
		}
		if d.HasAnnotation("Singular") {
			if s, ok := strings.CutSuffix(d.Name, "s"); ok && s != "" {
				out = append(out, alias{s, false})
			}
			out = append(out, alias{"clear" + c, false})
		}
		return out
	}
	if d.Kind == model.KindMethod {
		for _, p := range []string{"get", "is", "set"} {
			if rest, ok := strings.CutPrefix(d.Name, p); ok && rest != "" && unicode.IsUpper(rune(rest[0])) {
				out = append(out, alias{decapitalize(rest), true})
				if p == "is" {
					out = append(out, alias{d.Name, true})
				}
			}
		}
	}
	return out
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// decapitalize follows java.beans.Introspector: URL stays URL, Name -> name.
func decapitalize(s string) string {
	if len(s) > 1 && unicode.IsUpper(rune(s[0])) && unicode.IsUpper(rune(s[1])) {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// metaAnnotations gives custom annotations declared in the repository the
// meaning of the known annotations they are annotated with, e.g.
// `@Service @Retention(RUNTIME) annotation class UseCase`.
func (a *analyzer) metaAnnotations() {
	sets := []rules.Set{a.r.RootTypes, a.r.RootMembers, a.r.BoundTypes, a.r.DataTypes, a.r.Inject}
	for changed := true; changed; {
		changed = false
		for _, d := range a.decls {
			if d.Kind != model.KindAnnotation {
				continue
			}
			for _, s := range sets {
				if s[d.Name] {
					continue
				}
				for _, ann := range d.Annotations {
					if s[ann.Name] {
						s[d.Name] = true
						changed = true
						break
					}
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Roots

func (a *analyzer) mark(d *model.Decl, why Reason) {
	if _, ok := a.live[d]; ok {
		return
	}
	a.live[d] = why
	a.queue = append(a.queue, d)
}

func (a *analyzer) roots() {
	for _, d := range a.decls {
		if why, ok := a.rootReason(d); ok {
			a.mark(d, why)
		}
	}
	for _, f := range a.files {
		for _, r := range f.TopRefs {
			a.resolveRef(f, r.Name, nil)
		}
		for _, q := range f.TopQual {
			a.resolveQualified(q, nil)
		}
		for _, s := range f.TopStr {
			a.resolveString(f, s, nil, false)
		}
	}
	names := make([]string, 0, len(a.res.ResourceNames))
	for n := range a.res.ResourceNames {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		why := Reason{Kind: "resource", Detail: "named in " + a.res.ResourceNames[n][0]}
		if t, ok := a.typesByFQN[n]; ok {
			a.mark(t, why)
			continue
		}
		for _, d := range a.topByFQN[n] {
			a.mark(d, why)
		}
		// pkg.Type.member (e.g. Spring XML factory-method, Ktor module refs)
		if i := strings.LastIndexByte(n, '.'); i > 0 {
			if t, ok := a.typesByFQN[n[:i]]; ok {
				for _, m := range t.Members {
					if m.Name == n[i+1:] {
						a.mark(m, why)
					}
				}
			}
		}
	}
}

func (a *analyzer) rootReason(d *model.Decl) (Reason, bool) {
	if a.opts.Keep != nil && a.opts.Keep.MatchString(d.FQN()) {
		return Reason{Kind: "root", Detail: "matches -keep"}, true
	}
	if d.Kind.IsType() {
		for _, ann := range d.Annotations {
			if a.r.RootTypes[ann.Name] {
				return Reason{Kind: "root", Detail: "@" + ann.Name}, true
			}
		}
		if d.Kind == model.KindInterface && a.isRepository(d) {
			return Reason{Kind: "root", Detail: "Spring Data repository"}, true
		}
		if a.opts.Tests && d.File.Test && d.Owner == nil && isTestClassName(d.Name) {
			return Reason{Kind: "root", Detail: "test class"}, true
		}
	} else {
		for _, ann := range d.Annotations {
			if !a.r.RootMembers[ann.Name] {
				continue
			}
			// An injected field that is never read is genuinely unused, so
			// injection only roots methods (setter / constructor injection).
			if d.Kind.IsVariable() && a.r.Inject[ann.Name] {
				continue
			}
			return Reason{Kind: "root", Detail: "@" + ann.Name}, true
		}
		for _, p := range d.ParamAnnotations {
			if a.r.RootParams[p] {
				return Reason{Kind: "root", Detail: "@" + p + " parameter"}, true
			}
		}
		if d.Name == "main" && (d.Kind == model.KindFunction ||
			d.Kind == model.KindMethod && d.Params <= 1 && (d.File.Lang == model.Java || d.HasAnnotation("JvmStatic"))) {
			return Reason{Kind: "root", Detail: "main"}, true
		}
	}
	if a.opts.Library && !d.File.Test && a.isPublicAPI(d) {
		return Reason{Kind: "root", Detail: "public API (-library)"}, true
	}
	return Reason{}, false
}

func isTestClassName(n string) bool {
	for _, s := range []string{"Test", "Tests", "Spec", "IT", "TestCase", "Suite"} {
		if strings.HasSuffix(n, s) {
			return true
		}
	}
	return strings.HasPrefix(n, "Test")
}

func (a *analyzer) isPublicAPI(d *model.Decl) bool {
	for x := d; x != nil; x = x.Owner {
		if x.File.Lang == model.Kotlin {
			if x.Has("private") || x.Has("internal") {
				return false
			}
		} else if !x.Has("public") && !x.Has("protected") {
			return false
		}
	}
	return true
}

// ownerRoot reports whether member d is live whenever its owning type is:
// it is invoked by the runtime rather than by a visible call.
func (a *analyzer) ownerRoot(d *model.Decl) (Reason, bool) {
	o := d.Owner
	if d.Has("override") || d.HasAnnotation("Override") {
		if a.r.ObjectMethods[d.Name] {
			return Reason{Kind: "override", From: o, Detail: "overrides Object." + d.Name}, true
		}
		if a.hasExternalAncestor(o) {
			return Reason{Kind: "override", From: o, Detail: "overrides a library method"}, true
		}
	}
	if d.Has("operator") && a.r.KotlinOperators[d.Name] {
		return Reason{Kind: "override", From: o, Detail: "operator " + d.Name}, true
	}
	if a.r.Serialization[d.Name] {
		return Reason{Kind: "override", From: o, Detail: "java.io serialisation"}, true
	}
	for _, ann := range o.Annotations {
		if a.r.BoundTypes[ann.Name] && (d.Kind.IsVariable() || isAccessor(d)) {
			return Reason{Kind: "bound", From: o, Detail: "bound reflectively by @" + ann.Name}, true
		}
	}
	for _, ann := range d.Annotations {
		if a.r.OwnerMembers[ann.Name] {
			return Reason{Kind: "bound", From: o, Detail: "@" + ann.Name}, true
		}
	}
	for _, ann := range d.Annotations {
		if ann.Name == "MethodSource" && len(ann.Strings) == 0 {
			// JUnit: factory method with the same name as the test.
			for _, m := range o.Members {
				if m != d && m.Name == d.Name {
					a.mark(m, Reason{Kind: "string", From: d, Detail: "@MethodSource"})
				}
			}
		}
	}
	return Reason{}, false
}

func isAccessor(d *model.Decl) bool {
	if d.Kind != model.KindMethod {
		return false
	}
	for _, p := range []string{"get", "is", "set"} {
		if rest, ok := strings.CutPrefix(d.Name, p); ok && rest != "" && unicode.IsUpper(rune(rest[0])) {
			return (p == "set" && d.Params == 1) || (p != "set" && d.Params == 0)
		}
	}
	return false
}

// supertypes resolves t's declared supertypes to repository types; names
// with no visible repository type are returned in external.
func (a *analyzer) supertypes(t *model.Decl) (internal []*model.Decl, external []string) {
	for _, s := range t.Supertypes {
		found := false
		for _, c := range a.typesByName[s] {
			if c != t && a.typeVisible(c, t.File) {
				internal = append(internal, c)
				found = true
			}
		}
		if !found {
			external = append(external, s)
		}
	}
	return
}

// hasExternalAncestor reports whether t inherits from a type defined outside
// the repository, whose code may call t's overriding methods.
func (a *analyzer) hasExternalAncestor(t *model.Decl) bool {
	switch a.extMemo[t] {
	case 1, 2:
		return false
	case 3:
		return true
	}
	a.extMemo[t] = 1
	in, ext := a.supertypes(t)
	res := len(ext) > 0 || t.Kind == model.KindEnum || t.Kind == model.KindRecord
	for _, s := range in {
		if !res && a.hasExternalAncestor(s) {
			res = true
		}
	}
	a.extMemo[t] = 2
	if res {
		a.extMemo[t] = 3
	}
	return res
}

func (a *analyzer) isRepository(t *model.Decl) bool {
	switch a.repoMemo[t] {
	case 1, 2:
		return false
	case 3:
		return true
	}
	a.repoMemo[t] = 1
	in, ext := a.supertypes(t)
	res := false
	for _, e := range ext {
		if a.r.RepositorySupertypes[e] {
			res = true
		}
	}
	for _, s := range in {
		if !res && (a.r.RepositorySupertypes[s.Name] && s.Kind == model.KindInterface || a.isRepository(s)) {
			res = true
		}
	}
	a.repoMemo[t] = 2
	if res {
		a.repoMemo[t] = 3
	}
	return res
}

// ---------------------------------------------------------------------------
// Propagation

func (a *analyzer) process(d *model.Decl) {
	if d.Owner != nil {
		a.mark(d.Owner, Reason{Kind: "member", From: d})
	}
	if d.Kind.IsType() {
		for _, m := range d.Members {
			if m.Kind.IsType() {
				continue
			}
			if why, ok := a.ownerRoot(m); ok {
				a.mark(m, why)
			} else if from, ok := a.referenced(m); ok {
				a.mark(m, Reason{Kind: "ref", From: from})
			}
		}
	}
	for _, r := range d.Refs {
		a.resolveRef(d.File, r.Name, d)
	}
	for _, q := range d.Qualified {
		a.resolveQualified(q, d)
	}
	for _, s := range d.Strings {
		a.resolveString(d.File, s, d, false)
	}
	for _, s := range d.AnnStrs {
		a.resolveString(d.File, s, d, true)
	}
}

// referenced reports whether live code already used a name denoting m.
func (a *analyzer) referenced(m *model.Decl) (*model.Decl, bool) {
	for _, al := range memberAliases(m) {
		if m.IsPrivate() {
			if from, ok := a.fileNames[m.File][al.name]; ok && (!al.kotlinOnly || m.File.Lang == model.Kotlin) {
				return from, true
			}
			continue
		}
		names := a.refNames
		if al.kotlinOnly {
			names = a.ktNames
		}
		if from, ok := names[al.name]; ok {
			return from, true
		}
	}
	return nil, false
}

func (a *analyzer) resolveRef(f *model.File, name string, from *model.Decl) {
	why := Reason{Kind: "ref", From: from}
	if from == nil {
		why = Reason{Kind: "root", Detail: "file-level reference in " + f.Rel}
	}
	if imp, ok := a.importAlias[f][name]; ok {
		if t, ok := a.typesByFQN[imp.Path]; ok {
			a.mark(t, why)
		}
		for _, d := range a.topByFQN[imp.Path] {
			a.mark(d, why)
		}
		name = imp.Last()
	}
	for _, t := range a.typesByName[name] {
		if a.typeVisible(t, f) {
			a.mark(t, why)
		}
	}
	a.useMemberName(f, name, from, why)
}

func (a *analyzer) useMemberName(f *model.File, name string, from *model.Decl, why Reason) {
	if _, ok := a.refNames[name]; !ok {
		a.refNames[name] = from
	}
	if f.Lang == model.Kotlin {
		if _, ok := a.ktNames[name]; !ok {
			a.ktNames[name] = from
		}
	}
	fn := a.fileNames[f]
	if fn == nil {
		fn = map[string]*model.Decl{}
		a.fileNames[f] = fn
	}
	if _, ok := fn[name]; !ok {
		fn[name] = from
	}
	for _, e := range a.alias[name] {
		m := e.decl
		if e.kotlinOnly && f.Lang != model.Kotlin {
			continue
		}
		if m.IsPrivate() && m.File != f {
			continue
		}
		if m.Owner == nil {
			a.mark(m, why)
		} else if _, ok := a.live[m.Owner]; ok {
			a.mark(m, why)
		}
		// otherwise: deferred until the owner becomes live (see process)
	}
}

func (a *analyzer) resolveQualified(q string, from *model.Decl) {
	why := Reason{Kind: "ref", From: from}
	if t, ok := a.typesByFQN[q]; ok {
		a.mark(t, why)
	}
	for _, d := range a.topByFQN[q] {
		a.mark(d, why)
	}
}

var identToken = regexp.MustCompile(`[A-Za-z_$][\w$]*(?:\.[A-Za-z_$][\w$]*)*`)
var plainIdent = regexp.MustCompile(`^[A-Za-z_$][\w$]*$`)

// resolveString handles names hidden in string literals: fully-qualified
// class names (Class.forName, @ConditionalOnClass(name=...)), and member
// names used reflectively (@MethodSource("args"), SpEL in @PreAuthorize,
// ReflectionTestUtils.setField(x, "field")).
func (a *analyzer) resolveString(f *model.File, s string, from *model.Decl, inAnnotation bool) {
	why := Reason{Kind: "string", From: from, Detail: "named in string literal"}
	if from == nil {
		why.Kind = "root"
	}
	if !inAnnotation {
		n := strings.ReplaceAll(s, "$", ".")
		if t, ok := a.typesByFQN[n]; ok {
			a.mark(t, why)
		}
		if plainIdent.MatchString(s) {
			a.useMemberName(f, s, from, why)
		}
		return
	}
	for _, tok := range identToken.FindAllString(s, -1) {
		if t, ok := a.typesByFQN[tok]; ok {
			a.mark(t, why)
		}
		// "com.x.Foo#method" / "@bean.method(#arg)": every segment may be a member.
		for _, part := range strings.Split(tok, ".") {
			a.useMemberName(f, part, from, why)
		}
	}
}

// typeVisible approximates Java/Kotlin name resolution for a simple type
// name used in file f: same file, same package, explicit or wildcard import.
// Nested types are matched by name alone (they can be inherited).
func (a *analyzer) typeVisible(t *model.Decl, f *model.File) bool {
	if t.IsPrivate() && t.File != f {
		return false
	}
	if t.Owner != nil || t.File == f || t.File.Package == f.Package {
		return true
	}
	fqn := t.FQN()
	for _, imp := range f.Imports {
		if imp.Wildcard {
			if imp.Path == t.File.Package {
				return true
			}
		} else if imp.Path == fqn {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Findings

func (a *analyzer) findings() []Finding {
	var out []Finding
	for _, d := range a.decls {
		if _, ok := a.live[d]; ok {
			continue
		}
		// Report only the outermost dead declaration: members of a dead type
		// are implied.
		if d.Owner != nil {
			if _, ok := a.live[d.Owner]; !ok {
				continue
			}
		}
		c, note := a.classify(d)
		out = append(out, Finding{Decl: d, Confidence: c, Note: note})
	}
	sort.SliceStable(out, func(i, j int) bool {
		x, y := out[i].Decl, out[j].Decl
		if x.File.Rel != y.File.Rel {
			return x.File.Rel < y.File.Rel
		}
		if x.Line != y.Line {
			return x.Line < y.Line
		}
		return x.Col < y.Col
	})
	return out
}

var dtoName = regexp.MustCompile(`(Dto|DTO|Request|Response|Payload|Json|Body|Form)$`)

func (a *analyzer) isDataLike(t *model.Decl) (string, bool) {
	if t == nil {
		return "", false
	}
	for _, ann := range t.Annotations {
		if a.r.DataTypes[ann.Name] {
			return "@" + ann.Name, true
		}
	}
	switch {
	case t.Has("data"):
		return "data class", true
	case t.Kind == model.KindRecord:
		return "record", true
	case dtoName.MatchString(t.Name):
		return "DTO-like name", true
	}
	return "", false
}

// classify assigns a confidence to a dead declaration: how likely it is that
// a mechanism the analysis cannot see (reflection) still uses it.
func (a *analyzer) classify(d *model.Decl) (Confidence, string) {
	for _, ann := range d.Annotations {
		if !a.r.IsKnown(ann.Name) && !a.inRepoAnns[ann.Name] {
			return Medium, "annotated with @" + ann.Name + ", which may be used by a framework"
		}
	}
	if d.Kind.IsVariable() || isAccessor(d) {
		if why, ok := a.isDataLike(d.Owner); ok {
			return Low, "may be accessed reflectively (" + why + ")"
		}
	}
	if isAccessor(d) && d.Has("public") {
		return Medium, "bean accessor; may be used by serialisation or templates"
	}
	if d.Kind == model.KindField && d.Owner != nil {
		// A field behind a public getter/setter is as uncertain as the accessor.
		for _, al := range memberAliases(d)[1:] {
			for _, m := range d.Owner.Members {
				if m.Name == al.name && isAccessor(m) && m.Has("public") {
					return Medium, "backs bean accessor " + m.Name
				}
			}
		}
	}
	if d.Kind.IsVariable() {
		for _, ann := range d.Annotations {
			if a.r.Inject[ann.Name] {
				return High, "injected by @" + ann.Name + " but never used"
			}
		}
		if o := d.Owner; o != nil && a.isBean(o) && (d.CtorParam ||
			d.Has("final") && !d.Has("static") && o.HasAnnotation("RequiredArgsConstructor", "AllArgsConstructor")) {
			return High, "injected via constructor but never used"
		}
	}
	return High, ""
}

func (a *analyzer) isBean(t *model.Decl) bool {
	for _, ann := range t.Annotations {
		if a.r.RootTypes[ann.Name] {
			return true
		}
	}
	return false
}

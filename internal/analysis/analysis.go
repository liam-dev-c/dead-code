// Package analysis computes which declarations are reachable from the
// program's roots and reports the rest as dead.
//
// The approach follows golang.org/x/tools/cmd/deadcode: start from roots
// (main functions, framework entry points, names mentioned in resource files)
// and repeatedly add whatever live code references. There is no type
// resolution, so members are resolved by name in the spirit of Rapid Type
// Analysis: a use of `foo` reaches every member named `foo` whose owning type
// is itself live, and a live method reaches its overrides in live subtypes.
//
// Errors are biased towards keeping code alive. Declarations that may still
// be used reflectively are reported with lower confidence, and so is code
// reachable only from them.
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

type Reason struct {
	// root, resource, ref, string, member (owner of a live member), override,
	// bound (used by a framework once its owner is live) or soft (a medium/low
	// finding treated as a root to grade the code it reaches).
	Kind   string
	From   *model.Decl // the live declaration that made this one live; nil for roots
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
	topByFQN    map[string][]*model.Decl  // Kotlin top-level members: pkg.name and pkg.FileKt.name
	alias       map[string][]aliasEntry   // reference name -> non-private members it may denote
	privAlias   map[fileName][]aliasEntry // (file, reference name) -> private members
	inRepoAnns  map[string]bool
	importAlias map[*model.File]map[string]model.Import
	memberImps  map[*model.File]*memberImports
	textNames   map[string]string // words in strings of unknown annotations -> annotation

	live  map[*model.Decl]Reason
	queue []*model.Decl
	// Member names used by live code, with the argument counts they were
	// called with (-1 for non-call uses) and the first declaration to use them.
	refNames  map[string]uses
	ktNames   map[string]*model.Decl // names used from Kotlin, which may be Java getters
	fileNames map[*model.File]map[string]uses

	extMemo   map[*model.Decl]int // 0 unknown, 1 visiting, 2 no, 3 yes
	repoMemo  map[*model.Decl]int
	superMemo map[*model.Decl]supers
	libAnc    map[*model.Decl][]string
	learned   map[libMethod]bool            // library methods overridden with @Override somewhere
	subtypes  map[*model.Decl][]*model.Decl // direct in-repo subtypes

	// A name used from a given file resolves the same way every time:
	// remember which (file, name) pairs were already resolved.
	doneRefs map[fileName]bool
	// Non-private members are resolved once per name and language.
	doneNames map[langName]bool
}

type fileName struct {
	f    *model.File
	name string
}

type langName struct {
	kotlin bool
	name   string
	args   int
}

type uses map[int]*model.Decl

// first returns a use that a call to m could be: an unknown-arity use, or a
// call with an argument count m accepts.
func (u uses) first(m *model.Decl) (*model.Decl, bool) {
	if from, ok := u[-1]; ok {
		return from, true
	}
	args := make([]int, 0, len(u))
	for n := range u {
		args = append(args, n)
	}
	sort.Ints(args)
	for _, n := range args {
		if m.AcceptsArgs(n) {
			return u[n], true
		}
	}
	return nil, false
}

func (u uses) add(args int, from *model.Decl) bool {
	if _, ok := u[args]; ok {
		return false
	}
	u[args] = from
	return true
}

// memberImports are a file's imports of members (Java `import static`,
// Kotlin imports of object members). Code using an imported member never
// names its owner, so the import is what makes the owner live.
type memberImports struct {
	explicit map[string][]*model.Decl // member name -> owning types
	wildcard []*model.Decl            // owners of `import static a.B.*`
}

type libMethod struct {
	super, name string
	params      int
}

type supers struct {
	internal []*model.Decl
	external []string
}

func Run(res *parse.Result, opts Options) *Result {
	if opts.Rules == nil {
		opts.Rules = rules.Default()
	}
	a := &analyzer{
		opts: opts, r: opts.Rules, files: res.Files, res: res,
		typesByName: map[string][]*model.Decl{}, typesByFQN: map[string]*model.Decl{},
		topByFQN: map[string][]*model.Decl{}, alias: map[string][]aliasEntry{},
		privAlias:  map[fileName][]aliasEntry{},
		inRepoAnns: map[string]bool{}, importAlias: map[*model.File]map[string]model.Import{},
		memberImps: map[*model.File]*memberImports{}, textNames: map[string]string{},
		live: map[*model.Decl]Reason{}, refNames: map[string]uses{},
		ktNames: map[string]*model.Decl{}, fileNames: map[*model.File]map[string]uses{},
		extMemo: map[*model.Decl]int{}, repoMemo: map[*model.Decl]int{},
		superMemo: map[*model.Decl]supers{}, subtypes: map[*model.Decl][]*model.Decl{},
		libAnc: map[*model.Decl][]string{}, learned: map[libMethod]bool{},
		doneRefs: map[fileName]bool{}, doneNames: map[langName]bool{},
	}
	a.index()
	a.learnLibraryMethods()
	a.metaAnnotations()
	a.roots()
	a.drain()

	live := make(map[*model.Decl]Reason, len(a.live))
	for d, r := range a.live {
		live[d] = r
	}
	// Uncertainty propagates: code reachable only from a declaration that is
	// itself possibly used (medium), or possibly serialised (low), inherits
	// that confidence. Treat those declarations as soft roots, one level at
	// a time, and record the level at which everything else became reachable.
	level := map[*model.Decl]Confidence{}
	note := map[*model.Decl]string{}
	for _, lvl := range []Confidence{Medium, Low} {
		for _, d := range a.decls {
			if _, ok := a.live[d]; ok {
				continue
			}
			if c, n := a.classify(d); c == lvl {
				a.mark(d, Reason{Kind: "soft", Detail: n})
			}
		}
		a.drain()
		for d, r := range a.live {
			if _, ok := live[d]; ok {
				continue
			}
			if _, ok := level[d]; ok {
				continue
			}
			level[d] = lvl
			if r.Kind != "soft" {
				note[d] = "reachable only from " + a.softRoot(d).LocalName()
			}
		}
	}
	return &Result{Decls: a.decls, Live: live, Findings: a.findings(live, level, note)}
}

func (a *analyzer) drain() {
	for len(a.queue) > 0 {
		d := a.queue[0]
		a.queue = a.queue[1:]
		a.process(d)
	}
}

// softRoot follows the reason chain from d back to the soft root it came from.
func (a *analyzer) softRoot(d *model.Decl) *model.Decl {
	seen := map[*model.Decl]bool{}
	for cur := d; cur != nil && !seen[cur]; cur = a.live[cur].From {
		seen[cur] = true
		if a.live[cur].Kind == "soft" {
			return cur
		}
	}
	return d
}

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
				if d.IsPrivate() {
					k := fileName{f, e.name}
					a.privAlias[k] = append(a.privAlias[k], aliasEntry{d, e.kotlinOnly})
				} else {
					a.alias[e.name] = append(a.alias[e.name], aliasEntry{d, e.kotlinOnly})
				}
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
	for _, f := range a.files {
		a.indexMemberImports(f)
	}
	for _, t := range a.decls {
		if t.Kind.IsType() {
			in, _ := a.supertypes(t)
			for _, s := range in {
				a.subtypes[s] = append(a.subtypes[s], t)
			}
		}
	}
}

func (a *analyzer) indexMemberImports(f *model.File) {
	mi := &memberImports{explicit: map[string][]*model.Decl{}}
	for _, imp := range f.Imports {
		// Kotlin has no static imports: any import may name an object member.
		if f.Lang == model.Java && !imp.Static {
			continue
		}
		if imp.Wildcard {
			if t, ok := a.typesByFQN[strings.TrimSuffix(imp.Path, ".Companion")]; ok {
				mi.wildcard = append(mi.wildcard, t)
			}
			continue
		}
		if _, isType := a.typesByFQN[imp.Path]; isType {
			continue
		}
		i := strings.LastIndexByte(imp.Path, '.')
		if i < 0 {
			continue
		}
		// Companion members are folded into their class: a.Foo.Companion.bar.
		owner := strings.TrimSuffix(imp.Path[:i], ".Companion")
		if t, ok := a.typesByFQN[owner]; ok {
			mi.explicit[imp.Last()] = append(mi.explicit[imp.Last()], t)
		}
	}
	if len(mi.explicit) > 0 || len(mi.wildcard) > 0 {
		a.memberImps[f] = mi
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
			a.resolveRef(f, r, nil)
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
	if strings.HasSuffix(d.File.Path, ".aj") {
		// AspectJ aspects are woven into other code, not called. Their syntax
		// is parsed approximately (as Java), so treat everything as a root.
		return Reason{Kind: "root", Detail: "AspectJ source"}, true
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
	if n, ok := a.r.ObjectMethods[d.Name]; ok && d.Params == n && canOverride(d) {
		return Reason{Kind: "override", From: o, Detail: "overrides Object." + d.Name}, true
	}
	if d.Has("override") || d.HasAnnotation("Override") {
		if a.hasExternalAncestor(o) {
			return Reason{Kind: "override", From: o, Detail: "overrides a library method"}, true
		}
	} else if d.File.Lang == model.Java && canOverride(d) {
		// Java's @Override is optional. If another class in the repository
		// overrides the same library method with the annotation, this is
		// an override too.
		for _, ext := range a.libraryAncestors(o) {
			if a.learned[libMethod{ext, d.Name, d.Params}] {
				return Reason{Kind: "override", From: o,
					Detail: "implements " + ext + "." + d.Name + ", seen with @Override elsewhere"}, true
			}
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
	if s, ok := a.superMemo[t]; ok {
		return s.internal, s.external
	}
	defer func() { a.superMemo[t] = supers{internal, external} }()
	for _, s := range t.Supertypes {
		if strings.Contains(s, ".") {
			if c, ok := a.typesByFQN[s]; ok {
				internal = append(internal, c)
			} else {
				external = append(external, model.LastSegment(s))
			}
			continue
		}
		certain := false
		for _, c := range a.typesByName[s] {
			if c != t && a.typeVisible(c, t.File) {
				internal = append(internal, c)
				// Nested types are matched by name alone; trust the match only
				// for top-level types (checked against imports) or the same file.
				certain = certain || c.Owner == nil || c.File == t.File
			}
		}
		if !certain {
			external = append(external, s) // may also be a library type
		}
	}
	return
}

// libraryAncestors returns the library types that t explicitly extends or
// implements, directly or through repository types. Marker interfaces are
// left out, and so are implicit supertypes (Object, Enum, Record); compare
// hasExternalAncestor.
func (a *analyzer) libraryAncestors(t *model.Decl) []string {
	if v, ok := a.libAnc[t]; ok {
		return v
	}
	a.libAnc[t] = nil // breaks cycles in malformed hierarchies
	var out []string
	seen := map[string]bool{}
	add := func(e string) {
		if !seen[e] && !a.r.MarkerInterfaces[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	in, ext := a.supertypes(t)
	for _, e := range ext {
		add(e)
	}
	for _, s := range in {
		for _, e := range a.libraryAncestors(s) {
			add(e)
		}
	}
	a.libAnc[t] = out
	return out
}

// learnLibraryMethods records which library methods the repository overrides
// with @Override or `override`: an annotated override of nothing in the
// repository must override a method of one of its owner's library ancestors.
func (a *analyzer) learnLibraryMethods() {
	for _, d := range a.decls {
		if !canOverride(d) || !(d.Has("override") || d.HasAnnotation("Override")) {
			continue
		}
		if a.overridden(d, false) != nil {
			continue
		}
		for _, ext := range a.libraryAncestors(d.Owner) {
			a.learned[libMethod{ext, d.Name, d.Params}] = true
		}
	}
}

// hasExternalAncestor reports whether t inherits from a type defined outside
// the repository, including implicit ones, whose code may call t's overrides.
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
			} else if base := a.liveOverridden(m); base != nil {
				a.mark(m, Reason{Kind: "override", From: base, Detail: "overrides " + base.LocalName()})
			}
		}
	}
	if canOverride(d) {
		a.markOverriders(d.Owner, d, map[*model.Decl]bool{})
	}
	for _, r := range d.Refs {
		a.resolveRef(d.File, r, d)
	}
	for _, q := range d.Qualified {
		a.resolveQualified(q, d)
	}
	for _, s := range d.Strings {
		a.resolveString(d.File, s, d, false)
	}
	for _, s := range d.AnnStrs {
		if a.r.IsCodeString(s.Annotation, s.Attribute, s.Value) {
			a.resolveString(d.File, s.Value, d, true)
		} else {
			a.annotationText(s, d)
		}
	}
}

// canOverride, overrides, markOverriders and liveOverridden implement dynamic
// dispatch through repository supertypes: a live method (called, or an entry
// point such as an @GetMapping on an interface) reaches its overrides in every
// live subtype. This is the RTA rule, with overriding approximated by name and
// parameter count.
func canOverride(m *model.Decl) bool {
	return m.Kind == model.KindMethod && m.Owner != nil && !m.Has("static") && !m.IsPrivate()
}

func overrides(sub, base *model.Decl) bool {
	if !canOverride(sub) || sub.Name != base.Name || sub.Params != base.Params {
		return false
	}
	// Kotlin requires the modifier; Java's @Override is optional.
	return sub.File.Lang == model.Java || sub.Has("override")
}

// markOverriders marks overrides of m in live subtypes of t. Overrides in
// subtypes that are not live yet are found by liveOverridden when they are.
func (a *analyzer) markOverriders(t, m *model.Decl, seen map[*model.Decl]bool) {
	for _, sub := range a.subtypes[t] {
		if seen[sub] {
			continue
		}
		seen[sub] = true
		if _, ok := a.live[sub]; ok {
			for _, mm := range sub.Members {
				if overrides(mm, m) {
					a.mark(mm, Reason{Kind: "override", From: m, Detail: "overrides " + m.LocalName()})
				}
			}
		}
		a.markOverriders(sub, m, seen)
	}
}

func (a *analyzer) liveOverridden(m *model.Decl) *model.Decl { return a.overridden(m, true) }

// overridden returns a repository method that m overrides, optionally only
// a live one.
func (a *analyzer) overridden(m *model.Decl, onlyLive bool) *model.Decl {
	if !canOverride(m) {
		return nil
	}
	seen := map[*model.Decl]bool{}
	var walk func(t *model.Decl) *model.Decl
	walk = func(t *model.Decl) *model.Decl {
		in, _ := a.supertypes(t)
		for _, s := range in {
			if seen[s] {
				continue
			}
			seen[s] = true
			for _, base := range s.Members {
				_, live := a.live[base]
				if (live || !onlyLive) && base.Kind == model.KindMethod && overrides(m, base) {
					return base
				}
			}
			if b := walk(s); b != nil {
				return b
			}
		}
		return nil
	}
	return walk(m.Owner)
}

// referenced reports whether live code already used a name denoting m, in a
// call m could accept.
func (a *analyzer) referenced(m *model.Decl) (*model.Decl, bool) {
	for _, al := range memberAliases(m) {
		if al.kotlinOnly {
			// Kotlin property syntax for a Java getter: arity does not apply.
			if m.IsPrivate() {
				if from, ok := a.fileNames[m.File][al.name][-1]; ok && m.File.Lang == model.Kotlin {
					return from, true
				}
			} else if from, ok := a.ktNames[al.name]; ok {
				return from, true
			}
			continue
		}
		u := a.refNames[al.name]
		if m.IsPrivate() {
			u = a.fileNames[m.File][al.name]
		}
		if from, ok := u.first(m); ok {
			return from, true
		}
	}
	return nil, false
}

func (a *analyzer) resolveRef(f *model.File, r model.Ref, from *model.Decl) {
	why := Reason{Kind: "ref", From: from}
	if from == nil {
		why = Reason{Kind: "root", Detail: "file-level reference in " + f.Rel}
	}
	name := r.Name
	if imp, ok := a.importAlias[f][name]; ok {
		name = imp.Last()
	}
	if k := (fileName{f, r.Name}); !a.doneRefs[k] {
		// Type resolution does not depend on arity: do it once per file.
		a.doneRefs[k] = true
		if imp, ok := a.importAlias[f][r.Name]; ok {
			if t, ok := a.typesByFQN[imp.Path]; ok {
				a.mark(t, why)
			}
			for _, d := range a.topByFQN[imp.Path] {
				a.mark(d, why)
			}
		}
		for _, t := range a.typesByName[name] {
			if a.typeVisible(t, f) {
				a.mark(t, why)
			}
		}
	}
	a.useMemberName(f, name, r.Args, from, why)
}

// useMemberName records a use of a member name from file f, as a call with
// args arguments (or -1), and marks the members it may denote.
func (a *analyzer) useMemberName(f *model.File, name string, args int, from *model.Decl, why Reason) {
	fn := a.fileNames[f]
	if fn == nil {
		fn = map[string]uses{}
		a.fileNames[f] = fn
	}
	if fn[name] == nil {
		fn[name] = uses{}
	}
	if !fn[name].add(args, from) {
		return
	}
	if mi := a.memberImps[f]; mi != nil {
		for _, t := range mi.explicit[name] {
			a.mark(t, why)
		}
		for _, t := range mi.wildcard {
			if hasMember(t, name) {
				a.mark(t, why)
			}
		}
	}
	if a.refNames[name] == nil {
		a.refNames[name] = uses{}
	}
	a.refNames[name].add(args, from)
	kotlin := f.Lang == model.Kotlin
	if kotlin && args < 0 {
		if _, ok := a.ktNames[name]; !ok {
			a.ktNames[name] = from
		}
	}
	a.useCandidates(a.privAlias[fileName{f, name}], kotlin, args, why)
	if k := (langName{kotlin, name, args}); !a.doneNames[k] {
		a.doneNames[k] = true
		a.useCandidates(a.alias[name], kotlin, args, why)
	}
}

func hasMember(t *model.Decl, name string) bool {
	for _, m := range t.Members {
		for _, al := range memberAliases(m) {
			if al.name == name {
				return true
			}
		}
	}
	return false
}

// useCandidates marks the members a used name may denote. Members whose
// owner is not live yet are picked up by referenced() when it becomes live.
func (a *analyzer) useCandidates(es []aliasEntry, kotlin bool, args int, why Reason) {
	for _, e := range es {
		if e.kotlinOnly && (!kotlin || args >= 0) {
			continue
		}
		if !e.kotlinOnly && !e.decl.AcceptsArgs(args) {
			continue
		}
		m := e.decl
		if m.Owner == nil {
			a.mark(m, why)
		} else if _, ok := a.live[m.Owner]; ok {
			a.mark(m, why)
		}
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

// spelVariable matches SpEL variables such as #status, #root and #this, which
// name parameters and context objects rather than members. A # directly after
// an identifier (com.x.Foo#method, as in @MethodSource) is not a variable.
var spelVariable = regexp.MustCompile(`(^|[^\w$])#[A-Za-z_$][\w$]*`)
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
			a.useMemberName(f, s, -1, from, why)
		}
		return
	}
	for _, tok := range identToken.FindAllString(spelVariable.ReplaceAllString(s, "$1"), -1) {
		if t, ok := a.typesByFQN[tok]; ok {
			a.mark(t, why)
		}
		// "com.x.Foo#method" / "@bean.method(#arg)": every segment may be a member.
		for _, part := range strings.Split(tok, ".") {
			a.useMemberName(f, part, -1, from, why)
		}
	}
}

// annotationText handles annotation strings that are not code: paths,
// placeholders, names, messages. They may still hold a class name
// (@ConditionalOnClass(name = "com.x.Foo")). In an annotation the rules do not
// know, any string might name a member, so its words are remembered: a dead
// member with such a name is reported with medium confidence, not kept alive.
func (a *analyzer) annotationText(s model.AnnString, from *model.Decl) {
	unknown := !a.r.IsKnown(s.Annotation) || a.inRepoAnns[s.Annotation]
	for _, tok := range identToken.FindAllString(s.Value, -1) {
		if t, ok := a.typesByFQN[tok]; ok {
			a.mark(t, Reason{Kind: "string", From: from, Detail: "named in @" + s.Annotation})
		}
		if !unknown {
			continue
		}
		for _, part := range strings.Split(tok, ".") {
			if _, ok := a.textNames[part]; !ok {
				a.textNames[part] = s.Annotation
			}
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

func (a *analyzer) findings(live map[*model.Decl]Reason, level map[*model.Decl]Confidence, notes map[*model.Decl]string) []Finding {
	var out []Finding
	for _, d := range a.decls {
		if _, ok := live[d]; ok {
			continue
		}
		// Report only the outermost dead declaration: members of a dead type
		// are implied.
		if d.Owner != nil {
			if _, ok := live[d.Owner]; !ok {
				continue
			}
		}
		c, note := a.classify(d)
		if l, ok := level[d]; ok && l > c {
			c = l
			if n := notes[d]; n != "" {
				note = n
			}
		}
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
		if ann.Name == "SuppressWarnings" || ann.Name == "Suppress" {
			for _, s := range ann.Strings {
				if s == "unused" || s == "UnusedDeclaration" || s == "UNUSED_PARAMETER" {
					return Medium, "explicitly marked as unused-but-kept"
				}
			}
		}
	}
	if ann, ok := a.textNames[d.Name]; ok {
		return Medium, "named in a string of @" + ann + ", which may refer to it"
	}
	// Java does not require @Override: a method of a type with a library
	// supertype may implement it (e.g. for a newer library version).
	if d.Kind == model.KindMethod && d.File.Lang == model.Java && canOverride(d) &&
		d.Owner.Kind != model.KindInterface && !d.Has("abstract") &&
		!d.HasAnnotation("Override") && len(a.libraryAncestors(d.Owner)) > 0 {
		return Medium, "may override a method of a library supertype"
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

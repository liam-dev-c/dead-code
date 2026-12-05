// Package parse discovers Java/Kotlin sources and resource files in a
// repository and extracts declarations and references from them.
package parse

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/java"
	"github.com/smacker/go-tree-sitter/kotlin"

	"github.com/liam-dev-c/dead-code/internal/model"
)

// Result is everything extracted from a repository.
type Result struct {
	Root  string
	Files []*model.File
	// ResourceNames are dotted names (candidate FQNs) found in non-source
	// files such as Spring XML, spring.factories, META-INF/services and YAML.
	ResourceNames map[string][]string // name -> files mentioning it
}

// Options controls discovery.
type Options struct {
	IncludeTests bool
}

// Directories that never contain sources worth analysing. Generated sources
// below build/ and target/ are still read (see isGeneratedSourceDir) because
// annotation processors such as MapStruct emit code that calls user code.
var skipDirs = map[string]bool{
	".git": true, ".gradle": true, ".idea": true, ".mvn": true, "node_modules": true,
	".kotlin": true, "out": true, ".svn": true, ".hg": true, "bin": true,
}

var resourceExts = map[string]bool{
	".xml": true, ".yml": true, ".yaml": true, ".properties": true,
	".factories": true, ".imports": true, ".conf": true, ".json": true,
	".kts": true, ".gradle": true, ".ftl": true, ".html": true, ".jsp": true,
	".vm": true, ".graphqls": true, ".sql": true, ".groovy": true,
}

// Load walks root and parses every Java and Kotlin file found.
func Load(root string, opts Options) (*Result, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	var sources, resources []string
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entries are skipped
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if path == root {
				return nil
			}
			name := d.Name()
			if inSourceTree(rel) {
				// Below src/ every directory is a package (or source set).
				if !opts.IncludeTests && IsTestPath(rel+"/") {
					return filepath.SkipDir
				}
				return nil
			}
			if skipDirs[name] {
				return filepath.SkipDir
			}
			if (name == "build" || name == "target") && !hasGeneratedSources(path) {
				return filepath.SkipDir
			}
			if !opts.IncludeTests && IsTestPath(rel+"/") {
				return filepath.SkipDir
			}
			return nil
		}
		inBuild := isUnderBuildDir(rel)
		switch ext := filepath.Ext(path); {
		case ext == ".java" || ext == ".kt" || ext == ".aj":
			if inBuild && !strings.Contains(filepath.ToSlash(rel), "/generated") {
				return nil
			}
			sources = append(sources, path)
		case !inBuild && (resourceExts[ext] || strings.Contains(filepath.ToSlash(rel), "META-INF/services/")):
			resources = append(resources, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(sources)

	res := &Result{Root: root, Files: make([]*model.File, len(sources))}
	var wg sync.WaitGroup
	jobs := make(chan int)
	for w := 0; w < runtime.NumCPU(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			jp, kp := sitter.NewParser(), sitter.NewParser()
			jp.SetLanguage(java.GetLanguage())
			kp.SetLanguage(kotlin.GetLanguage())
			for i := range jobs {
				res.Files[i] = parseFile(root, sources[i], jp, kp)
			}
		}()
	}
	for i := range sources {
		jobs <- i
	}
	close(jobs)
	wg.Wait()

	files := res.Files[:0]
	for _, f := range res.Files {
		if f != nil {
			files = append(files, f)
		}
	}
	res.Files = files
	res.ResourceNames = scanResources(root, resources)
	return res, nil
}

func parseFile(root, path string, jp, kp *sitter.Parser) *model.File {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	rel, _ := filepath.Rel(root, path)
	f := &model.File{Path: path, Rel: filepath.ToSlash(rel), Test: IsTestPath(rel)}
	f.Generated = isGenerated(f.Rel, src)
	p := jp
	if strings.HasSuffix(path, ".kt") {
		f.Lang = model.Kotlin
		p = kp
	}
	tree, err := p.ParseCtx(context.Background(), nil, src)
	if err != nil {
		return nil
	}
	defer tree.Close()
	w := &walker{f: f, src: src}
	if f.Lang == model.Kotlin {
		w.kotlin(tree.RootNode(), ctx{})
	} else {
		w.java(tree.RootNode(), ctx{})
	}
	return f
}

// Source sets holding tests or benchmarks: src/test, src/integrationTest,
// src/testFixtures, src/jmh, ... Case-sensitive so that "latest" is not a test.
var testSourceSet = regexp.MustCompile(`^(test|tests|testFixtures|it|jmh|[a-z][A-Za-z0-9]*Test|[a-z][A-Za-z0-9]*Tests)$`)

// IsTestPath reports whether a repository-relative path is test code. In the
// Maven/Gradle layout that is decided by the source set directly below src/
// (a package named "test", as in org.springframework.test, is production
// code). Without a src/ directory, a top-level test/ or tests/ counts.
func IsTestPath(rel string) bool {
	segs := strings.Split(filepath.ToSlash(rel), "/")
	segs = segs[:len(segs)-1]
	for i, s := range segs {
		if s == "src" {
			return i+1 < len(segs) && testSourceSet.MatchString(segs[i+1])
		}
	}
	for _, s := range segs {
		if s == "test" || s == "tests" {
			return true
		}
	}
	return false
}

// isUnderBuildDir reports whether rel is inside a build output directory
// (module/build, module/target). Directories below src/ are packages, so
// org/example/build is not a build directory.
func isUnderBuildDir(rel string) bool {
	for _, s := range strings.Split(filepath.ToSlash(rel), "/") {
		switch s {
		case "src":
			return false
		case "build", "target":
			return true
		}
	}
	return false
}

// inSourceTree reports whether rel is below a src/ directory.
func inSourceTree(rel string) bool {
	for _, s := range strings.Split(filepath.ToSlash(rel), "/") {
		if s == "src" {
			return true
		}
	}
	return false
}

func hasGeneratedSources(dir string) bool {
	for _, sub := range []string{"generated", "generated-sources", "generated-test-sources"} {
		if st, err := os.Stat(filepath.Join(dir, sub)); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

var generatedMarkers = [][]byte{
	[]byte("@Generated"), []byte("@javax.annotation.Generated"),
	[]byte("@javax.annotation.processing.Generated"), []byte("DO NOT EDIT"),
	[]byte("Code generated"), []byte("Automatically generated"),
}

func isGenerated(rel string, src []byte) bool {
	if isUnderBuildDir(rel) {
		return true
	}
	head := src
	if len(head) > 4096 {
		head = head[:4096]
	}
	for _, m := range generatedMarkers {
		if bytes.Contains(head, m) {
			return true
		}
	}
	return false
}

var dottedName = regexp.MustCompile(`[A-Za-z_$][\w$]*(?:[.$][A-Za-z_$][\w$]*)+`)

func scanResources(root string, paths []string) map[string][]string {
	out := map[string][]string{}
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil || st.Size() > 8<<20 {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		seen := map[string]bool{}
		for _, m := range dottedName.FindAll(b, -1) {
			name := strings.ReplaceAll(string(m), "$", ".")
			if !seen[name] {
				seen[name] = true
				out[name] = append(out[name], rel)
			}
		}
		// META-INF/services/<interface FQN>: the file name itself names a type.
		if i := strings.Index(rel, "META-INF/services/"); i >= 0 {
			name := rel[i+len("META-INF/services/"):]
			out[name] = append(out[name], rel)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Shared walker state.

type ctx struct {
	owner  *model.Decl // enclosing type, for new member declarations
	target *model.Decl // declaration that receives references; nil = file root
	inBody bool        // inside executable code: nested declarations are local
	inAnn  bool        // inside an annotation
	// noStrings is set inside annotations whose string arguments are not
	// names (@SuppressWarnings("unused") must not reference a member "unused").
	noStrings bool
	// companion is set inside a Kotlin companion object body: its members
	// are attributed to the enclosing type and treated as static.
	companion bool
}

type walker struct {
	f   *model.File
	src []byte
}

func (w *walker) text(n *sitter.Node) string { return string(w.src[n.StartByte():n.EndByte()]) }

func (w *walker) newDecl(kind model.Kind, name string, n *sitter.Node, c ctx) *model.Decl {
	p := n.StartPoint()
	d := &model.Decl{Kind: kind, Name: name, Owner: c.owner, File: w.f,
		Line: int(p.Row) + 1, Col: int(p.Column) + 1, Modifiers: map[string]bool{}}
	if c.owner != nil {
		c.owner.Members = append(c.owner.Members, d)
	}
	w.f.Decls = append(w.f.Decls, d)
	return d
}

func (w *walker) addRef(c ctx, name string, n *sitter.Node) {
	r := model.Ref{Name: name, Line: int(n.StartPoint().Row) + 1}
	if c.target == nil {
		w.f.TopRefs = append(w.f.TopRefs, r)
	} else {
		c.target.Refs = append(c.target.Refs, r)
	}
}

var qualifiedText = regexp.MustCompile(`^[A-Za-z_$][\w$]*(\.[A-Za-z_$][\w$]*)+$`)

func (w *walker) addQual(c ctx, n *sitter.Node) {
	t := strings.Join(strings.Fields(w.text(n)), "")
	if !qualifiedText.MatchString(t) {
		return
	}
	if c.target == nil {
		w.f.TopQual = append(w.f.TopQual, t)
	} else {
		c.target.Qualified = append(c.target.Qualified, t)
	}
}

// Annotations whose string arguments are free text or tool directives.
var textAnnotations = map[string]bool{
	"SuppressWarnings": true, "Suppress": true, "Deprecated": true, "DisplayName": true,
	"Description": true, "Schema": true, "Operation": true, "ApiOperation": true,
	"ApiModelProperty": true, "Parameter": true, "Tag": true, "Disabled": true,
	"Ignore": true, "Language": true, "ReplaceWith": true, "OptIn": true,
}

func (w *walker) addStr(c ctx, s string) {
	if s == "" || c.noStrings {
		return
	}
	switch {
	case c.target == nil:
		w.f.TopStr = append(w.f.TopStr, s)
	case c.inAnn:
		c.target.AnnStrs = append(c.target.AnnStrs, s)
	default:
		c.target.Strings = append(c.target.Strings, s)
	}
}

func lastSegment(s string) string {
	if i := strings.LastIndexByte(s, '.'); i >= 0 {
		return s[i+1:]
	}
	return s
}

func children(n *sitter.Node) []*sitter.Node {
	out := make([]*sitter.Node, 0, n.ChildCount())
	for i := 0; i < int(n.ChildCount()); i++ {
		out = append(out, n.Child(i))
	}
	return out
}

func firstChildOfType(n *sitter.Node, types ...string) *sitter.Node {
	for i := 0; i < int(n.ChildCount()); i++ {
		c := n.Child(i)
		for _, t := range types {
			if c.Type() == t {
				return c
			}
		}
	}
	return nil
}

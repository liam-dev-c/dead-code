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

type Result struct {
	Files []*model.File
	// ResourceNames are dotted names (candidate FQNs) found in non-source
	// files such as Spring XML, spring.factories, META-INF/services and YAML.
	ResourceNames map[string][]string // name -> files mentioning it
}

type Options struct {
	IncludeTests bool
}

// Directories outside src/ that never hold sources. build/ and target/ are
// handled separately: their generated sources are read (see
// hasGeneratedSources) because annotation processors such as MapStruct emit
// code that calls user code.
var skipDirs = map[string]bool{
	".git": true, ".gradle": true, ".idea": true, ".mvn": true, "node_modules": true,
	".kotlin": true, "out": true, ".svn": true, ".hg": true, "bin": true,
}

// Non-source files scanned for fully-qualified class names.
var resourceExts = map[string]bool{
	".xml": true, ".yml": true, ".yaml": true, ".properties": true,
	".factories": true, ".imports": true, ".conf": true, ".json": true,
	".kts": true, ".gradle": true, ".ftl": true, ".html": true, ".jsp": true,
	".vm": true, ".graphqls": true, ".sql": true, ".groovy": true,
}

// Load parses every .java, .kt and .aj (AspectJ, parsed as Java) file below
// root, skipping test source sets unless opts.IncludeTests is set, and scans
// resource files for class names.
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

	res := &Result{Files: make([]*model.File, len(sources))}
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

// Source sets holding production code. Checked-in generated sources
// (src/generated/java) are production code too, but are marked generated.
var prodSourceSets = map[string]bool{"main": true, "generated": true}

// Directories that follow a source set in the Maven/Gradle layout.
var langDirs = map[string]bool{
	"java": true, "kotlin": true, "resources": true, "groovy": true, "scala": true, "aspect": true,
}

// sourceSet returns the source set of a Maven/Gradle path such as
// mod/src/<set>/java/..., or false if rel does not follow that layout (for
// example an Ant-style src/com/x/Foo.java).
func sourceSet(rel string) (string, bool) {
	segs := strings.Split(filepath.ToSlash(rel), "/")
	for i, s := range segs {
		if s == "src" {
			if i+2 < len(segs) && langDirs[segs[i+2]] {
				return segs[i+1], true
			}
			return "", false
		}
	}
	return "", false
}

// IsTestPath reports whether a repository-relative path is outside production
// code:
//
//   - in the Maven/Gradle layout (mod/src/<set>/java/...), any source set
//     other than main and generated: test, integrationTest, jmh, docs, ...;
//   - any directory above src/ (or anywhere, outside that layout) whose name
//     contains a word such as test, integration, it or e2e: integration-tests/,
//     test-utils/, e2eTests/, and build/generated/.../test.
//
// Words are split on punctuation and camelCase, so latest/ and contest/ are
// production. Package directories below src/<set>/ never count, so
// org/springframework/test inside main is production.
func IsTestPath(rel string) bool {
	if set, ok := sourceSet(rel); ok && !prodSourceSets[set] {
		return true
	}
	segs := strings.Split(filepath.ToSlash(rel), "/")
	for _, s := range segs[:len(segs)-1] {
		if s == "src" {
			break
		}
		if testLike(s) {
			return true
		}
	}
	return false
}

var testWords = map[string]bool{
	"test": true, "tests": true, "testing": true, "integration": true, "it": true,
	"e2e": true, "testfixtures": true, "fixtures": true,
}

var wordBoundary = regexp.MustCompile(`[^A-Za-z0-9]+|([a-z0-9])([A-Z])`)

// testLike reports whether a directory name contains a test word:
// integration-tests, testUtils, e2e, it.
func testLike(name string) bool {
	for _, w := range strings.Fields(wordBoundary.ReplaceAllString(name, "$1 $2")) {
		if testWords[strings.ToLower(w)] {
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
	if set, _ := sourceSet(rel); set == "generated" || isUnderBuildDir(rel) {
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

type ctx struct {
	owner  *model.Decl // enclosing type, for new member declarations
	target *model.Decl // declaration that receives references; nil = file root
	inBody bool        // inside executable code: nested declarations are local
	inAnn  bool
	// noStrings is set inside annotations whose string arguments are not
	// names (@SuppressWarnings("unused") must not reference a member "unused").
	noStrings bool
	spelOnly  bool // see spelOnlyAnnotations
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
	if c.target == nil {
		w.f.TopRefs = append(w.f.TopRefs, name)
	} else {
		c.target.Refs = append(c.target.Refs, name)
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

// Identifiers in annotation strings normally count as member references, for
// @MethodSource("args"), SpEL such as @PreAuthorize("@authz.check(#id)"),
// mappedBy = "owner" or @Bean(initMethod = "init"). textAnnotations hold
// names, paths, keys, messages or data instead, and their strings are
// ignored. Leave out any annotation with a string attribute that names code.
var textAnnotations = map[string]bool{
	// Documentation and tool directives
	"SuppressWarnings": true, "Suppress": true, "Deprecated": true, "Description": true,
	"Language": true, "ReplaceWith": true, "OptIn": true, "RequiresOptIn": true,
	// Spring web and messaging: paths, media types, parameter and header names
	"RequestMapping": true, "GetMapping": true, "PostMapping": true, "PutMapping": true,
	"DeleteMapping": true, "PatchMapping": true, "HttpExchange": true, "GetExchange": true,
	"PostExchange": true, "PutExchange": true, "DeleteExchange": true, "PatchExchange": true,
	"RequestParam": true, "PathVariable": true, "RequestHeader": true, "CookieValue": true,
	"RequestPart": true, "RequestAttribute": true, "SessionAttribute": true,
	"SessionAttributes": true, "MatrixVariable": true, "CrossOrigin": true,
	"ResponseStatus": true, "ModelAttribute": true, "InitBinder": true,
	"MessageMapping": true, "SubscribeMapping": true, "SendTo": true, "SendToUser": true,
	"DestinationVariable": true, "Header": true, "FeignClient": true,
	// Spring beans and configuration: bean names, packages, resources, keys
	"Component": true, "Service": true, "Repository": true, "Controller": true,
	"RestController": true, "Configuration": true, "Qualifier": true, "Named": true,
	"DependsOn": true, "Scope": true, "Profile": true, "ActiveProfiles": true,
	"IfProfileValue": true, "ConfigurationProperties": true, "PropertySource": true,
	"TestPropertySource": true, "ImportResource": true, "ComponentScan": true,
	"EntityScan": true, "EnableJpaRepositories": true, "EnableMongoRepositories": true,
	"ConditionalOnProperty": true, "ConditionalOnResource": true, "Endpoint": true,
	"WebEndpoint": true, "ManagedResource": true, "Scheduled": true, "Async": true,
	"Transactional": true, "Secured": true, "RolesAllowed": true, "Timed": true,
	"Counted": true, "Observed": true, "SchedulerLock": true, "Sql": true,
	"WithMockUser": true, "WithUserDetails": true,
	// JAX-RS / CDI
	"Path": true, "Produces": true, "Consumes": true, "QueryParam": true, "PathParam": true,
	"HeaderParam": true, "FormParam": true, "CookieParam": true, "DefaultValue": true,
	// Bean Validation messages and patterns
	"Pattern": true, "Size": true, "Min": true, "Max": true, "NotNull": true, "NotBlank": true,
	"NotEmpty": true, "Email": true, "Positive": true, "PositiveOrZero": true, "Negative": true,
	"NegativeOrZero": true, "Past": true, "PastOrPresent": true, "Future": true,
	"FutureOrPresent": true, "DecimalMin": true, "DecimalMax": true, "Digits": true,
	"AssertTrue": true, "AssertFalse": true, "Null": true, "Length": true, "Range": true,
	"URL": true,
	// Persistence: table, column, sequence and collection names, SQL, JPQL
	"Table": true, "Column": true, "JoinColumn": true, "JoinColumns": true, "JoinTable": true,
	"SequenceGenerator": true, "TableGenerator": true, "GeneratedValue": true, "Index": true,
	"UniqueConstraint": true, "DiscriminatorColumn": true, "DiscriminatorValue": true,
	"CollectionTable": true, "Entity": true, "Formula": true, "Where": true, "SQLDelete": true,
	"SQLRestriction": true, "Query": true, "NamedQuery": true, "NamedNativeQuery": true,
	"Param": true, "Document": true, "Field": true, "Indexed": true,
	// Serialised names and formats
	"JsonProperty": true, "JsonAlias": true, "JsonFormat": true, "JsonTypeName": true,
	"JsonRootName": true, "SerializedName": true, "SerialName": true, "JsonNames": true,
	"XmlElement": true, "XmlRootElement": true, "XmlAttribute": true, "XmlElementWrapper": true,
	// OpenAPI / Swagger documentation
	"Schema": true, "Operation": true, "ApiOperation": true, "ApiModelProperty": true,
	"Parameter": true, "Tag": true, "ApiResponse": true, "ApiModel": true, "ApiParam": true,
	"Api": true, "ExampleObject": true, "Content": true, "ArraySchema": true,
	"SecurityRequirement": true, "Server": true, "Info": true, "OpenAPIDefinition": true,
	// Tests: display names, tags, data, resource paths, step text
	"DisplayName": true, "Disabled": true, "Ignore": true, "Tags": true, "ValueSource": true,
	"CsvSource": true, "CsvFileSource": true, "EnumSource": true,
	"EnabledIfEnvironmentVariable": true, "DisabledIfEnvironmentVariable": true,
	"EnabledIfSystemProperty": true, "DisabledIfSystemProperty": true,
	"Given": true, "When": true, "Then": true, "And": true, "But": true,
	// picocli
	"Command": true, "Option": true, "Parameters": true,
}

// spelOnlyAnnotations take property placeholders (${...}) that are not code,
// but may also take SpEL (#{bean.method()}) that is: only strings containing
// SpEL count.
var spelOnlyAnnotations = map[string]bool{
	"Value": true, "KafkaListener": true, "RabbitListener": true, "JmsListener": true,
	"SqsListener": true,
}

func (w *walker) addStr(c ctx, s string) {
	if s == "" || c.noStrings || c.spelOnly && !strings.Contains(s, "#{") {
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

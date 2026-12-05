// Command deadcode reports unreachable classes, methods, fields and
// properties in Java and Kotlin repositories.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/liam-dev-c/dead-code/internal/analysis"
	"github.com/liam-dev-c/dead-code/internal/parse"
	"github.com/liam-dev-c/dead-code/internal/report"
	"github.com/liam-dev-c/dead-code/internal/rules"
)

const usage = `The deadcode command reports unreachable code in Java and Kotlin projects.

Usage: deadcode [flags] [dir]

The analysis starts from roots and reports every class, method, field and
property that cannot be reached from them. Roots are:

  - main methods and Kotlin top-level main functions;
  - framework entry points: Spring beans and @Bean methods, request
    mappings, listeners and scheduled jobs, JPA entities and callbacks,
    Jackson creators, JAX-RS/CDI resources, JUnit tests (with -test), ...;
  - classes named in resource files (Spring XML, spring.factories,
    AutoConfiguration.imports, META-INF/services, YAML, properties);
  - with -library, the public API.

Reachability uses the reference graph: a declaration that is used only by
dead code is dead too. Method calls are resolved by name, and a method is
live only if its owning class is live. Overrides of library methods (e.g.
Runnable.run) are live whenever their class is.

Lombok is understood: generated accessors (@Getter/@Setter/@Data/@Value),
builders (@Builder, @Singular) and withers keep the backing fields alive.

Each finding has a confidence: high (no known mechanism uses it), medium
(it carries an unrecognised annotation, or is a public bean accessor) or
low (it is a member of a serialised data type and may be used by
reflection). By default only high-confidence findings are shown.

Flags:
`

func main() {
	fs := flag.NewFlagSet("deadcode", flag.ExitOnError)
	var (
		test       = fs.Bool("test", false, "include test sources: tests become roots, and test code is reported")
		filter     = fs.String("filter", "", "report only declarations whose fully-qualified name matches this regular expression")
		generated  = fs.Bool("generated", false, "report dead code in generated files")
		whylive    = fs.String("whylive", "", "show a path from a root to the named declaration (FQN, Class.member or name)")
		asJSON     = fs.Bool("json", false, "output JSON records")
		format     = fs.String("f", "", "format output records using a Go text/template (see -json for fields)")
		library    = fs.Bool("library", false, "treat the public API as roots (for libraries)")
		keepAnns   = fs.String("keep-annotation", "", "comma-separated annotation names that make a declaration a root")
		keep       = fs.String("keep", "", "regular expression of fully-qualified names to treat as roots")
		confidence = fs.String("confidence", "high", "minimum confidence to report: high, medium or low")
		fail       = fs.Bool("fail", false, "exit with status 1 if any dead code is reported")
	)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), usage)
		fs.PrintDefaults()
	}
	_ = fs.Parse(os.Args[1:])

	dir := "."
	switch fs.NArg() {
	case 0:
	case 1:
		dir = fs.Arg(0)
	default:
		fatalf("expected at most one directory")
	}
	minConf, ok := analysis.ParseConfidence(*confidence)
	if !ok {
		fatalf("invalid -confidence %q", *confidence)
	}
	var filterRE, keepRE *regexp.Regexp
	if *filter != "" {
		filterRE = mustCompile("filter", *filter)
	}
	if *keep != "" {
		keepRE = mustCompile("keep", *keep)
	}
	r := rules.Default()
	for _, a := range strings.Split(*keepAnns, ",") {
		if a = strings.TrimPrefix(strings.TrimSpace(a), "@"); a != "" {
			r.RootTypes.Add(a)
			r.RootMembers.Add(a)
		}
	}

	res, err := parse.Load(dir, parse.Options{IncludeTests: *test})
	if err != nil {
		fatalf("%v", err)
	}
	if len(res.Files) == 0 {
		fatalf("no Java or Kotlin sources found in %s", dir)
	}
	out := analysis.Run(res, analysis.Options{Rules: r, Library: *library, Keep: keepRE, Tests: *test})

	if *whylive != "" {
		matches := report.Find(out.Decls, *whylive)
		if len(matches) == 0 {
			fatalf("no declaration named %q", *whylive)
		}
		for i, d := range matches {
			if i > 0 {
				fmt.Println()
			}
			report.WhyLive(os.Stdout, out, d)
		}
		return
	}

	var findings []analysis.Finding
	for _, f := range out.Findings {
		d := f.Decl
		switch {
		case f.Confidence > minConf:
		case d.File.Generated && !*generated:
		case filterRE != nil && !filterRE.MatchString(d.FQN()):
		default:
			findings = append(findings, f)
		}
	}
	pkgs := report.Group(findings)
	var w io.Writer = os.Stdout
	switch {
	case *asJSON:
		err = report.JSON(w, pkgs)
	case *format != "":
		err = report.Text(w, pkgs, *format)
	default:
		err = report.Text(w, pkgs, report.DefaultTemplate)
	}
	if err != nil {
		fatalf("%v", err)
	}
	if *fail && len(findings) > 0 {
		os.Exit(1)
	}
}

func mustCompile(flag, expr string) *regexp.Regexp {
	re, err := regexp.Compile(expr)
	if err != nil {
		fatalf("invalid -%s: %v", flag, err)
	}
	return re
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "deadcode: "+format+"\n", args...)
	os.Exit(2)
}

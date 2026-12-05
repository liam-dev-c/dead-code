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

It reports every class, method, field and property that cannot be reached
from the program's roots: main methods, framework entry points (Spring,
JPA, Jackson, JAX-RS/CDI, JUnit with -test, ...), classes named in resource
files, and with -library the public API. Code used only by dead code is
dead too. Lombok-generated accessors and builders keep their fields alive.

Each finding has a confidence: high (nothing known uses it), medium (an
unrecognised annotation, a public bean accessor, a possible override of a
library method) or low (a member of a serialised data type). Code reachable
only from a medium or low finding inherits that confidence. By default only
high-confidence findings are shown.

See README.md for the full model and its limitations.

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

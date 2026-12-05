// Package report renders analysis results.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"text/template"

	"github.com/liam-dev-c/dead-code/internal/analysis"
	"github.com/liam-dev-c/dead-code/internal/model"
)

// Package groups the dead declarations of one Java/Kotlin package. Its shape
// is the data model for -json and -f.
type Package struct {
	Name  string // package name, "" for the default package
	Decls []Decl
}

type Decl struct {
	Name       string // name qualified by enclosing types, e.g. Outer.method
	FQN        string
	Kind       string // class, interface, method, field, property, ...
	Lang       string
	Position   Position
	Confidence string // high, medium, low
	Note       string `json:",omitempty"`
	Generated  bool
	Test       bool
}

type Position struct {
	File      string
	Line, Col int
}

func (p Position) String() string { return fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Col) }

// Group converts findings into packages, sorted by package name; within a
// package, declarations stay in file/position order.
func Group(fs []analysis.Finding) []Package {
	byPkg := map[string]*Package{}
	var names []string
	for _, f := range fs {
		d := f.Decl
		p, ok := byPkg[d.File.Package]
		if !ok {
			p = &Package{Name: d.File.Package}
			byPkg[d.File.Package] = p
			names = append(names, d.File.Package)
		}
		p.Decls = append(p.Decls, Decl{
			Name: d.LocalName(), FQN: d.FQN(), Kind: d.Kind.String(), Lang: d.File.Lang.String(),
			Position:   Position{File: d.File.Rel, Line: d.Line, Col: d.Col},
			Confidence: f.Confidence.String(), Note: f.Note,
			Generated: d.File.Generated, Test: d.File.Test,
		})
	}
	sort.Strings(names)
	out := make([]Package, 0, len(names))
	for _, n := range names {
		out = append(out, *byPkg[n])
	}
	return out
}

// DefaultTemplate is the text format, one line per dead declaration.
const DefaultTemplate = `{{range .Decls}}{{.Position}}: unreachable {{.Kind}}: {{.Name}}` +
	`{{if ne .Confidence "high"}} [{{.Confidence}}]{{end}}{{if .Note}} ({{.Note}}){{end}}
{{end}}`

func Text(w io.Writer, pkgs []Package, tmpl string) error {
	t, err := template.New("deadcode").Parse(tmpl)
	if err != nil {
		return fmt.Errorf("invalid -f template: %v", err)
	}
	for _, p := range pkgs {
		if err := t.Execute(w, p); err != nil {
			return err
		}
	}
	return nil
}

func JSON(w io.Writer, pkgs []Package) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "\t")
	if pkgs == nil {
		pkgs = []Package{}
	}
	return enc.Encode(pkgs)
}

// WhyLive prints the chain of reasons that keeps d alive, starting at the
// root, in the manner of `deadcode -whylive`.
func WhyLive(w io.Writer, res *analysis.Result, d *model.Decl) {
	why, ok := res.Live[d]
	if !ok {
		fmt.Fprintf(w, "%s is unreachable\n", d.FQN())
		return
	}
	type step struct {
		d   *model.Decl
		why analysis.Reason
	}
	var chain []step
	seen := map[*model.Decl]bool{}
	for cur := d; cur != nil && !seen[cur]; {
		seen[cur] = true
		why = res.Live[cur]
		chain = append(chain, step{cur, why})
		cur = why.From
	}
	width := 0
	for _, s := range chain {
		width = max(width, len(s.why.Kind))
	}
	for i := len(chain) - 1; i >= 0; i-- {
		s := chain[i]
		arrow := "-->"
		if i == len(chain)-1 {
			arrow = "   "
		}
		detail := ""
		if s.why.Detail != "" {
			detail = "  [" + s.why.Detail + "]"
		}
		fmt.Fprintf(w, "%*s %s %s %s  %s:%d%s\n", width, s.why.Kind, arrow,
			s.d.Kind, s.d.FQN(), s.d.File.Rel, s.d.Line, detail)
	}
}

// Find resolves a -whylive argument: exact FQN matches win, then suffix
// matches (Outer.method), then simple names.
func Find(decls []*model.Decl, q string) []*model.Decl {
	var exact, local, simple []*model.Decl
	for _, d := range decls {
		switch {
		case d.FQN() == q:
			exact = append(exact, d)
		case d.LocalName() == q || strings.HasSuffix(d.FQN(), "."+q):
			local = append(local, d)
		case d.Name == q:
			simple = append(simple, d)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	if len(local) > 0 {
		return local
	}
	return simple
}

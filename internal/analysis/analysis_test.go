package analysis_test

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/liam-dev-c/dead-code/internal/analysis"
	"github.com/liam-dev-c/dead-code/internal/model"
	"github.com/liam-dev-c/dead-code/internal/parse"
)

// Fixture sources mark each declaration expected to be reported with a
// trailing comment on its line:
//
//	// dead            reported with high confidence
//	// dead:low        reported with the given confidence
//	// dead !test      reported only when test sources are excluded
var marker = regexp.MustCompile(`//\s*dead(?::(high|medium|low))?(\s+!test)?\s*$`)

func expected(t *testing.T, root string, withTests bool) []string {
	t.Helper()
	var out []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !(strings.HasSuffix(path, ".java") || strings.HasSuffix(path, ".kt")) {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if parse.IsTestPath(rel) && !withTests {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for line := 1; sc.Scan(); line++ {
			m := marker.FindStringSubmatch(sc.Text())
			if m == nil || (m[2] != "" && withTests) {
				continue
			}
			conf := m[1]
			if conf == "" {
				conf = "high"
			}
			out = append(out, fmt.Sprintf("%s:%d %s", filepath.ToSlash(rel), line, conf))
		}
		return sc.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

func run(t *testing.T, root string, opts analysis.Options) (*analysis.Result, []string) {
	t.Helper()
	res, err := parse.Load(root, parse.Options{IncludeTests: opts.Tests})
	if err != nil {
		t.Fatal(err)
	}
	out := analysis.Run(res, opts)
	var got []string
	for _, f := range out.Findings {
		got = append(got, fmt.Sprintf("%s:%d %s", f.Decl.File.Rel, f.Decl.Line, f.Confidence))
	}
	sort.Strings(got)
	return out, got
}

func diff(t *testing.T, got, want []string) {
	t.Helper()
	g, w := map[string]bool{}, map[string]bool{}
	for _, s := range got {
		g[s] = true
	}
	for _, s := range want {
		w[s] = true
	}
	for _, s := range want {
		if !g[s] {
			t.Errorf("not reported: %s", s)
		}
	}
	for _, s := range got {
		if !w[s] {
			t.Errorf("unexpected finding: %s", s)
		}
	}
}

func TestFixtures(t *testing.T) {
	for _, fx := range []string{"springapp", "edge"} {
		for _, tests := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/test=%v", fx, tests), func(t *testing.T) {
				root := filepath.Join("..", "..", "testdata", fx)
				_, got := run(t, root, analysis.Options{Tests: tests})
				diff(t, got, expected(t, root, tests))
			})
		}
	}
}

func TestLibraryMode(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "springapp")
	out, _ := run(t, root, analysis.Options{Library: true})
	for _, f := range out.Findings {
		d := f.Decl
		if d.File.Lang == model.Java && d.Has("public") && (d.Owner == nil || d.Owner.Has("public")) {
			t.Errorf("public API reported in -library mode: %s", d.FQN())
		}
	}
}

func TestWhyLiveChain(t *testing.T) {
	root := filepath.Join("..", "..", "testdata", "springapp")
	out, _ := run(t, root, analysis.Options{})
	var target *model.Decl
	for _, d := range out.Decls {
		if d.FQN() == "com.example.dto.UserDto.email" {
			target = d
		}
	}
	if target == nil {
		t.Fatal("UserDto.email not found")
	}
	var chain []string
	for d := target; d != nil; d = out.Live[d].From {
		chain = append(chain, d.LocalName())
	}
	want := "UserDto.email <- UserMapper.toDto <- UserService.find <- UserController.get"
	if got := strings.Join(chain, " <- "); got != want {
		t.Errorf("chain = %s, want %s", got, want)
	}
}

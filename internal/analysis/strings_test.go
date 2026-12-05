package analysis

import (
	"reflect"
	"testing"
)

func TestAnnotationStringTokens(t *testing.T) {
	for in, want := range map[string][]string{
		"@authz.check(#id)": {"authz.check"},
		// Properties of a variable are member uses (#user.email -> getEmail).
		"#root.method.name":         {"method.name"},
		"#this == null":             {"null"},
		"com.x.Foo#factory":         {"com.x.Foo", "factory"},
		"args":                      {"args"},
		"hasRole('ADMIN') and #u.x": {"hasRole", "ADMIN", "and", "x"},
	} {
		got := identToken.FindAllString(spelVariable.ReplaceAllString(in, "$1"), -1)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

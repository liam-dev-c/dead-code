package parse

import "testing"

func TestIsTestPath(t *testing.T) {
	for rel, want := range map[string]bool{
		"src/test/java/a/B.java":                        true,
		"mod/src/integrationTest/kotlin/a/B.kt":         true,
		"mod/src/testFixtures/java/a/B.java":            true,
		"mod/src/jmh/java/a/B.java":                     true,
		"src/main/java/org/springframework/test/A.java": false,
		"src/main/java/com/x/latest/A.java":             false,
		"src/main/java/com/x/contest/A.java":            false,
		"test/a/B.java":                                 true,
		"lib/a/B.java":                                  false,
	} {
		if got := IsTestPath(rel); got != want {
			t.Errorf("IsTestPath(%q) = %v, want %v", rel, got, want)
		}
	}
}

func TestIsUnderBuildDir(t *testing.T) {
	for rel, want := range map[string]bool{
		"mod/build/generated/source/kapt/main/a/B.kt":   true,
		"target/generated-sources/annotations/a/B.java": true,
		"src/main/java/com/x/build/A.java":              false,
		"src/main/java/org/x/aop/target/A.java":         false,
	} {
		if got := isUnderBuildDir(rel); got != want {
			t.Errorf("isUnderBuildDir(%q) = %v, want %v", rel, got, want)
		}
	}
}

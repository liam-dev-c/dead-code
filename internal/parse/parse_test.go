package parse

import "testing"

func TestIsTestPath(t *testing.T) {
	for rel, want := range map[string]bool{
		// Only the main and generated source sets are production.
		"src/main/java/a/B.java":                false,
		"src/main/kotlin/a/B.kt":                false,
		"src/generated/java/a/B.java":           false,
		"src/test/java/a/B.java":                true,
		"mod/src/integrationTest/kotlin/a/B.kt": true,
		"mod/src/testFixtures/java/a/B.java":    true,
		"mod/src/jmh/java/a/B.java":             true,
		"mod/src/docs/java/a/B.java":            true,
		"mod/src/e2e/java/a/B.java":             true,
		"src/test/java/":                        true,
		// Packages below a source set never count.
		"src/main/java/org/springframework/test/A.java": false,
		"src/main/java/com/x/integration/A.java":        false,
		// Modules named like tests are not production, whole words only.
		"integration-tests/src/main/java/a/B.java": true,
		"test-utils/src/main/java/a/B.java":        true,
		"services/e2eTests/src/main/java/a/B.java": true,
		"it/src/main/java/a/B.java":                true,
		"latest/src/main/java/a/B.java":            false,
		"contest-service/src/main/java/a/B.java":   false,
		"submit/src/main/java/a/B.java":            false,
		// Other layouts.
		"src/com/x/B.java": false,
		"test/a/B.java":    true,
		"lib/a/B.java":     false,
		"build/generated/source/kapt/test/a/B.kt": true,
		"build/generated/source/kapt/main/a/B.kt": false,
		"target/generated-test-sources/a/B.java":  true,
	} {
		if got := IsTestPath(rel); got != want {
			t.Errorf("IsTestPath(%q) = %v, want %v", rel, got, want)
		}
	}
}

func TestIsGeneratedSourceSet(t *testing.T) {
	if !isGenerated("src/generated/java/a/B.java", nil) {
		t.Error("src/generated should be generated")
	}
	if isGenerated("src/main/java/a/B.java", nil) {
		t.Error("src/main should not be generated")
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

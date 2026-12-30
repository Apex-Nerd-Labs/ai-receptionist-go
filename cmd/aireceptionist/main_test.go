package main

import (
	"os"
	"path/filepath"
	"testing"
)

func chdirRoot(t *testing.T) {
	t.Helper()
	wd, _ := os.Getwd()
	if err := os.Chdir(filepath.Join("..", "..")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
}

func TestConfigCheckExamples(t *testing.T) {
	chdirRoot(t)
	t.Setenv("EXAMPLE_RESEND_API_KEY", "placeholder")
	if code := cmdConfig([]string{"check"}); code != 0 {
		t.Fatalf("config check exit %d", code)
	}
}

func TestDemoAllScenarios(t *testing.T) {
	chdirRoot(t)
	if code := cmdDemo([]string{"--out", t.TempDir()}); code != 0 {
		t.Fatalf("demo exit %d", code)
	}
}

func TestLoadDotenvDoesNotOverride(t *testing.T) {
	p := filepath.Join(t.TempDir(), ".env")
	_ = os.WriteFile(p, []byte("# c\nexport A_TEST_ONE='quoted'\nA_TEST_TWO=existing\n"), 0o600)
	t.Setenv("A_TEST_TWO", "keep")
	_ = os.Unsetenv("A_TEST_ONE")
	loadDotenv(p)
	if os.Getenv("A_TEST_ONE") != "quoted" {
		t.Errorf("A_TEST_ONE=%q", os.Getenv("A_TEST_ONE"))
	}
	if os.Getenv("A_TEST_TWO") != "keep" {
		t.Errorf("overrode existing env")
	}
}

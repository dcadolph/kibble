package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dcadolph/kibble/internal/config"
	"github.com/google/go-cmp/cmp"
)

func TestLoadExamplesConfig(t *testing.T) {
	t.Parallel()

	t.Run("missing file", func(t *testing.T) {
		t.Parallel()
		cfg, err := config.LoadExamplesConfig(t.TempDir())
		if err != nil || cfg != nil {
			t.Errorf("got cfg=%v err=%v, want nil, nil", cfg, err)
		}
	})

	t.Run("malformed file", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, ".kibble.yml"), []byte(":\tnot yaml"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := config.LoadExamplesConfig(dir); err == nil {
			t.Error("want error for malformed yaml, got nil")
		}
	})

	t.Run("valid file", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		body := `version: 1
examples:
  packages: [age]
  env:
    TZ: UTC
  fixtures:
    - path: notes.md
      contents: hello
  substitutions:
    "<key>": dummy
  include: [testdata/.env]
  steps:
    - match: tool serve
      background: true
      readyLog: listening
    - match: tool check
      nonzeroOk: true
`
		if err := os.WriteFile(filepath.Join(dir, ".kibble.yml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.LoadExamplesConfig(dir)
		if err != nil {
			t.Fatal(err)
		}
		want := &config.ExamplesConfig{
			Packages:      []string{"age"},
			Env:           map[string]string{"TZ": "UTC"},
			Fixtures:      []config.Fixture{{Path: "notes.md", Contents: "hello"}},
			Substitutions: map[string]string{"<key>": "dummy"},
			Include:       []string{"testdata/.env"},
			Steps: []config.StepRule{
				{Match: "tool serve", Background: true, ReadyLog: "listening"},
				{Match: "tool check", NonzeroOK: true},
			},
		}
		if diff := cmp.Diff(want, cfg); diff != "" {
			t.Errorf("mismatch (-want +got):\n%s", diff)
		}
	})
}

// TestIncludeIsExact checks that an include entry names one file under the
// checkout, so no pattern, directory, or path elsewhere can send a file its
// author did not mean to name.
func TestIncludeIsExact(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name    string
		WantErr string
	}{
		{Name: ".env"},                                         // Test 0: a file that exists.
		{Name: "config/absent.env"},                            // Test 1: a clean checkout lacks what git ignores.
		{Name: "./.env"},                                       // Test 2: a leading dot is the same path.
		{Name: "*.env", WantErr: "no pattern"},                 // Test 3: a glob.
		{Name: "certs/[ab].pem", WantErr: "no pattern"},        // Test 4: a character class.
		{Name: "../.env", WantErr: "under the repository"},     // Test 5: above the checkout.
		{Name: "a/../../x", WantErr: "under the repository"},   // Test 6: above it by a detour.
		{Name: "/etc/passwd", WantErr: "under the repository"}, // Test 7: an absolute path.
		{Name: "~/.netrc", WantErr: "under the repository"},    // Test 8: the home directory.
		{Name: ".git/config", WantErr: "git directory"},        // Test 9: where CI keeps its token.
		{Name: "sub/.GIT/config", WantErr: "git directory"},    // Test 10: a disk that folds case.
		{Name: "certs", WantErr: "is a directory"},             // Test 11: a directory.
		{Name: "\"\"", WantErr: "empty"},                       // Test 12: nothing.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "certs"), 0o750); err != nil {
				t.Fatal(err)
			}
			name := test.Name
			if name != `""` {
				name = "'" + name + "'"
			}
			for file, body := range map[string]string{
				".env": "A=1", ".kibble.yml": "version: 1\nexamples:\n  include:\n    - " + name + "\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, err := config.LoadExamplesConfig(dir)
			switch {
			case test.WantErr == "" && err != nil:
				t.Errorf("error = %v, want none", err)
			case test.WantErr != "" && (err == nil || !strings.Contains(err.Error(), test.WantErr)):
				t.Errorf("error = %v, want one holding %q", err, test.WantErr)
			}
		})
	}
}

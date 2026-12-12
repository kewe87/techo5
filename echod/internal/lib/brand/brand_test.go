package brand

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestName(t *testing.T) {
	if got, want := Name(), "TECHO5 Jarvis Edition"; got != want {
		t.Errorf("Name() = %q, want %q", got, want)
	}
}

// The edition is written once, here; every screen and page reads it from this package, so a change of
// name is one line and no copy can drift. Comments may mention it; code may not repeat it.
func TestTheEditionIsDefinedOnlyHere(t *testing.T) {
	root := filepath.Join("..", "..", "..") // echod, from this package's directory
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Skip("not run from the package's directory")
	}
	var found []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(b), "\n") {
			if code := strings.TrimSpace(line); !strings.HasPrefix(code, "//") && strings.Contains(code, Edition) {
				found = append(found, filepath.ToSlash(path))
				break
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || !strings.HasSuffix(found[0], "lib/brand/brand.go") {
		t.Errorf("the edition's text is in %v, want only lib/brand/brand.go", found)
	}
}

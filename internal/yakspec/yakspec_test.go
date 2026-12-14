package yakspec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func load(t *testing.T, src string) (*Spec, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "release.yakspec")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(path)
}

func TestLoadRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, src, want string
	}{
		{"no packages", "output: \"build\"\n", "packages names nothing to render"},
		{"another version", "spec: \"yakspec/v2\"\npackages: [{source: \"web\"}]\n", `"yakspec/v2" is not a version`},
		{"an unknown key", "outputs: \"build\"\npackages: [{source: \"web\"}]\n", "outputs is not a key of a spec file"},
		{"an unknown package key", "packages: [{source: \"web\", name: \"x\"}]\n", "packages[0].name is not a key of a package"},
		{"a package without a source", "packages: [{context: {}}]\n", "packages[0] has no source"},
		{"a wrong type", "strict: \"no\"\npackages: [{source: \"web\"}]\n", "strict must be true or false, found string"},
		{"an unknown format", "format: \"xml\"\npackages: [{source: \"web\"}]\n", `format unknown output format "xml"`},
		{"two documents", "packages: []\n---\npackages: []\n", "holds one document, not 2"},
		{"a context schema", "schema $$ = {}\npackages: [{source: \"web\"}]\n", "cannot declare a schema for it"},
		{"a context schema before a flow mapping", "schema $$ = {}\n{packages: [{source: \"web\"}]}\n", "cannot declare a schema for it"},
		{"a context schema beside a spread", "---: [{packages: [{source: \"web\"}]}]\nschema $$ = {}\n", "cannot declare a schema for it"},
		{"the rules of version 1 at the top", "rules: {\"/\": \"out/\"}\npackages: [{source: \"web\"}]\n", "rules is not a key of a spec file"},
		{"the rules of version 1 in a package", "packages: [{source: \"web\", rules: {}}]\n", "packages[0].rules is not a key of a package"},
		{"a top-level render", "render: {rules: {\"/\": \"out/\"}}\npackages: [{source: \"web\"}]\n", "render is not a key of a spec file"},
		{"a package render", "packages: [{source: \"web\", render: {rules: {}}}]\n", "packages[0].render is not a key of a package; it takes source and context"},
		{"skipRenderDeps", "skipRenderDeps: true\npackages: [{source: \"web\"}]\n", "skipRenderDeps is not a key of a spec file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := load(t, tc.src)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestLoadRefusesASpecInsideAPackage(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "yak.pkg"), []byte("package:\n  name: web\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "release.yakspec")
	if err := os.WriteFile(path, []byte("packages: [{source: \".\"}]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "cannot belong to one") {
		t.Errorf("error = %v, want the package refused", err)
	}
}

func TestLoadImportsAFilePath(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "common.yakl"), []byte("_source: \"web\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "release.yakspec")
	src := "import common = \"common.yakl\"\npackages: [{source: common._source}]\n"
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := s.Packages[0].Source, filepath.Join(dir, "web"); got != want {
		t.Errorf("source = %q, want %q", got, want)
	}
}

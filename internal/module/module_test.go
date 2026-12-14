package module_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daluz/yak/internal/module"
)

// tree writes files under a fresh directory and returns it.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestResolve(t *testing.T) {
	dir := tree(t, map[string]string{
		"yak.pkg": "package:\n  name: app\ndependencies:\n" +
			"  - {name: a, source: one}\n  - {name: a.b, source: two}\n" +
			"  - {name: m, source: one/m.yak}\n  - {name: l, source: one/l.yakl}\n",
		"one/yak.pkg":       "package:\n  name: one\n",
		"one/b/c.yak":       "",
		"one/m.yak":         "",
		"one/l.yakl":        "",
		"two/yak.pkg":       "package:\n  name: two\n",
		"two/c.yak":         "",
		"app/main.yak":      "",
		"app/local/x.yak":   "",
		"app/sub/deep.yakl": "",
		"top.yak":           "",
	})
	from := filepath.Join(dir, "app", "main.yak")
	tests := []struct {
		path string
		want string
	}{
		{"a.b.c", "two/c.yak"},
		{"m", "one/m.yak"},
		{"l", "one/l.yakl"},
		{"app.local.x", "app/local/x.yak"},
		{"app.sub.deep", "app/sub/deep.yakl"},
		{"top", "top.yak"},
	}
	for _, tc := range tests {
		got, err := module.Resolve(from, strings.Split(tc.path, "."))
		if err != nil {
			t.Errorf("Resolve(%q) returned error: %v", tc.path, err)
			continue
		}
		if want := filepath.Join(dir, tc.want); got != want {
			t.Errorf("Resolve(%q) = %s, want %s", tc.path, got, want)
		}
	}
}

// TestResolveOutsideAPackage checks that a file in no package imports from
// its own directory.
func TestResolveOutsideAPackage(t *testing.T) {
	dir := tree(t, map[string]string{"app/main.yak": "", "app/lib/x.yak": ""})
	got, err := module.Resolve(filepath.Join(dir, "app", "main.yak"), []string{"lib", "x"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "app", "lib", "x.yak"); got != want {
		t.Errorf("Resolve = %s, want %s", got, want)
	}
}

// TestResolveVendored checks that a git dependency resolves into the vendor
// directory of its package, and that a package vendored there finds what it
// depends on beside it.
func TestResolveVendored(t *testing.T) {
	const lib = "  - {name: lib, source: \"git+https://example.com/acme/lib.git//pkgs/lib\", version: ^1.0.0}\n"
	const util = "  - {name: util, source: \"git+ssh://git@example.com/acme/util.git\", version: ^2.0.0}\n"
	const lock = "packages:\n" +
		"  example.com/acme/lib: {source: \"https://example.com/acme/lib.git\", version: v1.2.0, commit: a, hash: h1}\n" +
		"  example.com/acme/util: {source: \"ssh://git@example.com/acme/util.git\", version: 2.0.0, commit: b, hash: h2}\n"
	dir := tree(t, map[string]string{
		"yak.pkg":         "package:\n  name: app\ndependencies:\n" + lib,
		"yak.lock":        lock,
		"vendor/yak.lock": lock,
		"app.yak":         "",
		"vendor/example.com/acme/lib/pkgs/lib/yak.pkg": "package:\n  name: lib\ndependencies:\n" + util,
		"vendor/example.com/acme/lib/pkgs/lib/x.yakl":  "",
		"vendor/example.com/acme/util/yak.pkg":         "package:\n  name: util\n",
		"vendor/example.com/acme/util/y.yak":           "",
	})
	got, err := module.Resolve(filepath.Join(dir, "app.yak"), []string{"lib", "x"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "vendor/example.com/acme/lib/pkgs/lib/x.yakl"); got != want {
		t.Errorf("Resolve(lib.x) = %s, want %s", got, want)
	}
	got, err = module.Resolve(got, []string{"util", "y"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "vendor/example.com/acme/util/y.yak"); got != want {
		t.Errorf("Resolve(util.y) = %s, want %s", got, want)
	}

	for name, files := range map[string]map[string]string{
		"vendor/ is out of date": {"vendor/yak.lock": strings.Replace(lock, "commit: a", "commit: old", 1)},
		"yak.lock is out of date": {"yak.pkg": "package:\n  name: app\ndependencies:\n" +
			strings.Replace(lib, "^1.0.0", "^1.3.0", 1)},
	} {
		t.Run(name, func(t *testing.T) {
			for file, src := range files {
				orig, err := os.ReadFile(filepath.Join(dir, file))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.WriteFile(filepath.Join(dir, file), orig, 0o644) })
				if err := os.WriteFile(filepath.Join(dir, file), []byte(src), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			_, err := module.Resolve(filepath.Join(dir, "app.yak"), []string{"lib", "x"})
			if err == nil || !strings.Contains(err.Error(), "run yak sync") {
				t.Errorf("error = %v, want to be told to run yak sync", err)
			}
		})
	}
}

func TestSelectedPackageCannotHideMissingRootVendor(t *testing.T) {
	const lock = "packages:\n  example.com/lib: {source: https://example.com/lib.git, version: v1.0.0, commit: a, hash: h}\n"
	dir := tree(t, map[string]string{
		"yak.pkg": "package: {name: root}\n",
		"sub/yak.pkg": "package: {name: sub}\n" +
			"dependencies: [{name: lib, source: git+https://example.com/lib.git, version: ^1.0.0}]\n",
		"sub/yak.lock":                       lock,
		"sub/vendor/yak.lock":                lock,
		"sub/vendor/example.com/lib/yak.pkg": "package: {name: lib}\n",
	})
	root, err := module.ReadPackage(dir)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := module.ReadPackage(filepath.Join(dir, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	parent := module.NewContexts(nil)
	if _, err := parent.Enter(root, nil); err != nil {
		t.Fatal(err)
	}
	if err := module.NewContexts(nil).BindPackage(parent, sub); err != nil {
		t.Fatal(err)
	}
	if _, err := sub.Locate("lib"); err == nil || !strings.Contains(err.Error(), "run yak sync") {
		t.Errorf("missing root vendor: got %v, want to be told to run yak sync", err)
	}
}

func TestParseSource(t *testing.T) {
	tests := []struct {
		target string
		want   module.Source
	}{
		{"git+https://github.com/acme/lib.git@v1.2.0",
			module.Source{Repo: "https://github.com/acme/lib.git", Ref: "v1.2.0", Key: "github.com/acme/lib"}},
		{"git+https://github.com/acme/mono.git//pkgs/web@feature/x",
			module.Source{Repo: "https://github.com/acme/mono.git", Dir: "pkgs/web", Ref: "feature/x", Key: "github.com/acme/mono"}},
		{"git+ssh://git@gitlab.com:22/group/sub/lib",
			module.Source{Repo: "ssh://git@gitlab.com:22/group/sub/lib", Key: "gitlab.com/group/sub/lib"}},
		{"git+file:///srv/git/lib.git",
			module.Source{Repo: "file:///srv/git/lib.git", Key: "srv/git/lib"}},
		{"oci://ghcr.io/acme/lib:1.2.0",
			module.Source{OCI: true, Repo: "ghcr.io/acme/lib", Ref: "1.2.0", Key: "ghcr.io/acme/lib"}},
		{"oci://localhost:5000/acme/lib@sha256:abc",
			module.Source{OCI: true, Repo: "localhost:5000/acme/lib", Ref: "sha256:abc", Key: "localhost/acme/lib"}},
		{"oci://ghcr.io/acme/lib",
			module.Source{OCI: true, Repo: "ghcr.io/acme/lib", Key: "ghcr.io/acme/lib"}},
	}
	for _, tc := range tests {
		got, err := module.ParseSource(tc.target)
		if err != nil {
			t.Errorf("ParseSource(%q) returned error: %v", tc.target, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseSource(%q) = %+v, want %+v", tc.target, got, tc.want)
		}
	}
	for target, want := range map[string]string{
		"https://github.com/acme/lib.git":       "written as git+https://",
		"git+ftp://example.com/lib.git":         "cannot fetch over \"ftp\"",
		"git+https://github.com/acme/lib.git@":  "nothing follows",
		"git+https://github.com/acme/lib//../x": "is not a directory inside the repository",
		"git+https://github.com/":               "names no repository",
		"oci://ghcr.io":                         "names no repository",
		"oci://../victim:1":                     "names no repository",
		"git+https://host/..":                   "names no repository",
		"git+https://../../x":                   "names no repository",
	} {
		if _, err := module.ParseSource(target); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseSource(%q) error = %v, want it to contain %q", target, err, want)
		}
	}
}

func TestResolveErrors(t *testing.T) {
	const pkg = "package:\n  name: p\n"
	tests := []struct {
		name string
		pkg  string
		path string
		want string
	}{
		{"inside a mapped module", pkg + "dependencies:\n  - {name: m, source: m.yak}\n", "m.x", "is not inside a package"},
		{"a mapped package", pkg + "dependencies:\n  - {name: p, source: lib}\n", "p", "maps \"p\" to the package"},
		{"a mapped directory that is not a package", pkg + "dependencies:\n  - {name: p, source: plain}\n", "p.x", "which is not a package"},
		{"a mapped module that is missing", pkg + "dependencies:\n  - {name: m, source: gone.yak}\n", "m", "which does not exist"},
		{"mapping the standard library", pkg + "dependencies:\n  - {name: std.x, source: lib}\n", "q", "reserved for the standard library"},
		{"a name that is not a path", pkg + "dependencies:\n  - {name: a-b, source: lib}\n", "q", "is not a module path"},
		{"an OCI package that is not vendored", pkg + "dependencies:\n  - {name: r, source: \"oci://example.com/r\", version: ^1.0.0}\n", "r.x", "which is not vendored; run yak sync"},
		{"a git package that is not vendored", pkg + "dependencies:\n  - {name: r, source: \"git+https://example.com/r.git\", version: ^1.0.0}\n", "r.x", "which is not vendored; run yak sync"},
		{"an unknown field", pkg + "modules: {}\n", "q", "field modules not found"},
		{"a package without a name", "dependencies: []\n", "q", "the package has no name"},
		{"a name that is not an identifier", "package:\n  name: a-b\n", "q", "cannot name a package"},
		{"a context file above the package", pkg + "  context: ../ctx.yak\n", "q", "is not a path beneath the package root"},
		{"an absolute context file", pkg + "  context: /ctx.yak\n", "q", "is not a path beneath the package root"},
		{"a context file that is no template", pkg + "  context: ctx.yaml\n", "q", `the context file "ctx.yaml" is not a .yak template`},
		{"a list of context files", pkg + "  context: [ctx.yaml]\n", "q", "names one .yak template that answers the context, not a list"},
		{"a context that is no path", pkg + "  context: 1\n", "q", "package.context must name a .yak template"},
		{"two context keys", pkg + "  context: a.yak\nhooks: {context: b.yak}\n", "q", "only one of hooks.context and package.context"},
		{"one file for both hooks", pkg + "hooks: {context: a.yak, outputs: ./a.yak}\n", "q", "must name different templates"},
		{"unknown hook", pkg + "hooks: {before: a.yak}\n", "q", "field before not found"},
		{"outputs above the root", pkg + "hooks: {outputs: ../a.yak}\n", "q", "not a path beneath the package root"},
		{"outputs library", pkg + "hooks: {outputs: a.yakl}\n", "q", "not a .yak template"},
		{"non-string outputs", pkg + "hooks: {outputs: true}\n", "q", "hooks.outputs must name a .yak template"},
		{"dependencies that are a mapping", pkg + "dependencies:\n  p: lib\n", "q", "dependencies must be a list of entries of name, source and version"},
		{"a dependency that is no mapping", pkg + "dependencies:\n  - lib\n", "q", "dependencies[0] must be a mapping of name, source and version"},
		{"an unknown dependency key", pkg + "dependencies:\n  - {name: p, source: lib, ref: v1}\n", "q", "dependencies[0].ref is not a key of a dependency"},
		{"a source that is no string", pkg + "dependencies:\n  - {name: p, source: 1}\n", "q", "dependencies[0].source must be a string"},
		{"a dependency without a name", pkg + "dependencies:\n  - {source: lib}\n", "q", "dependencies[0] has no name"},
		{"a dependency without a source", pkg + "dependencies:\n  - {name: p}\n", "q", "dependencies[0] has no source"},
		{"a name given twice", pkg + "dependencies:\n  - {name: p, source: lib}\n  - {name: p, source: plain}\n", "q", `dependencies[1].name: "p" names two dependencies`},
		{"a local path with a version", pkg + "dependencies:\n  - {name: p, source: lib, version: ^1.0.0}\n", "q", "the local path lib has no version"},
		{"a remote source with a ref", pkg + "dependencies:\n  - {name: r, source: \"git+https://example.com/r.git@v1\", version: ^1.0.0}\n", "q", `names "v1"; leave it out of the source and give a version`},
		{"a remote source without a version", pkg + "dependencies:\n  - {name: r, source: \"oci://example.com/r\"}\n", "q", "dependencies[0] has no version"},
		{"a version that is no spec", pkg + "dependencies:\n  - {name: r, source: \"oci://example.com/r\", version: \"^1.x.0-\"}\n", "q", "dependencies[0].version: cannot read"},
		{"a package render", pkg + "render: {rules: {\"/\": \"out/\"}}\n", "q", "field render not found"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := tree(t, map[string]string{
				"yak.pkg": tc.pkg, "m.yak": "", "lib/yak.pkg": pkg, "lib/x.yak": "", "plain/x.yak": "",
			})
			_, err := module.Resolve(filepath.Join(dir, "main.yak"), strings.Split(tc.path, "."))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

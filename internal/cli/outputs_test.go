package cli_test

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPackageOutputs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "app")
	write(t, dir, "yak.pkg", `package: {name: app}
hooks: {context: _context.yak, outputs: _outputs.yak}
dependencies:
  - {name: cache, source: redis}
  - {name: helpers, source: ../helpers}
`)
	write(t, dir, "_context.yak", `<<: $$
revision: ($$?.revision ?? 0) + 1
`)
	plan := write(t, dir, "_outputs.yak", `import helpers.defaults

- template: "_always.yak"
- if $$.enabled then {dependency: "cache", context: {n: $$.revision}}
- if not $$.enabled then {template: "missing.yak"}
- glob: "deploy/**/*.yak"
  output: "group"
  context: {n: defaults.n}
- template: "deploy/a.yak"
  output: "other.toml"
  context: {n: 5}
`)
	write(t, dir, "_always.yak", "revision: $$.revision\n")
	write(t, dir, "ignored.yak", "enabled: $$.enabled\n")
	write(t, dir, "deploy/a.yak", "n: $$.n\n")
	write(t, dir, "deploy/sub/b.yak", "n: $$.n\n")
	write(t, dir, "deploy/.hidden.yak", "bad: fail(\"hidden\")\n")
	write(t, dir, "redis/yak.pkg", `package: {name: redis}
hooks: {context: defaults.yak, outputs: plans/list.yak}
dependencies: [{name: stats, source: ../stats}]
`)
	write(t, dir, "redis/defaults.yak", "n: $$.n + 1\n")
	write(t, dir, "redis/plans/list.yak", `[{glob: "**/*.yak"}, {dependency: "stats"}]`)
	write(t, dir, "redis/instance.yak", "n: $$.n\n")
	write(t, dir, "redis/vendor/evil.yak", "bad: fail(\"vendor\")\n")
	write(t, dir, "redis/nested/yak.pkg", "package: {name: nested}\n")
	write(t, dir, "redis/nested/notselected.yak", "bad: fail(\"nested\")\n")
	write(t, dir, "stats/yak.pkg", "package: {name: stats}\n")
	write(t, dir, "stats/app.yak", "n: $$.n\n")
	write(t, dir, "../helpers/yak.pkg", "package: {name: helpers}\nhooks: {outputs: missing.yak}\n")
	write(t, dir, "../helpers/defaults.yakl", "n: 4\n")
	ctx := write(t, dir, "config.yaml", "enabled: true\n")
	out := filepath.Join(t.TempDir(), "build")
	if _, err := run(t, "render", dir, "--output-dir", out, "-c", ctx); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"_always.yaml":            "revision: 1\n",
		"cache/instance.yaml":     "n: 2\n",
		"cache/stats/app.yaml":    "n: 2\n",
		"group/deploy/a.yaml":     "n: 4\n",
		"group/deploy/sub/b.yaml": "n: 4\n",
		"other.toml":              "n = 5\n",
	}
	if got := readAll(t, out); !maps.Equal(got, want) {
		t.Errorf("wrote %v, want %v", got, want)
	}
	if got, err := run(t, "render", plan, "-c", ctx); err != nil || !strings.Contains(got, "dependency: cache") {
		t.Errorf("inspecting plan: %q, %v", got, err)
	}
	if got, err := run(t, "render", filepath.Join(dir, "ignored.yak"), "-c", ctx); err != nil || got != "enabled: true\n" {
		t.Errorf("rendering one template: %q, %v", got, err)
	}
}

func TestSpecImportsApplyPackageContexts(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "config/yak.pkg", `package: {name: config}
dependencies: [{name: lib, source: ../lib}]
`)
	write(t, dir, "config/env.yakl", "import lib.info\nenv: info.env\n")
	write(t, dir, "lib/yak.pkg", "package: {name: lib}\nhooks: {context: defaults.yak}\n")
	write(t, dir, "lib/defaults.yak", "env: \"prod\"\n")
	write(t, dir, "lib/info.yakl", "env: $$?.env ?? \"dev\"\n")
	write(t, dir, "web/yak.pkg", "package: {name: web}\nhooks: {outputs: outputs.yak}\n")
	write(t, dir, "web/outputs.yak", `- template: "main.yak"
- if $$.env == "prod" then {template: "cache.yak"}
`)
	write(t, dir, "web/main.yak", "env: $$.env\n")
	write(t, dir, "web/cache.yak", "cache: true\n")
	spec := write(t, dir, "release.yakspec", `import config = "config/env.yakl"
context: {env: config.env}
packages: [{source: "web"}]
`)
	if _, err := run(t, "spec", "render", spec); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"web/main.yaml": "env: prod\n", "web/cache.yaml": "cache: true\n"}
	if got := readAll(t, filepath.Join(dir, "build")); !maps.Equal(got, want) {
		t.Errorf("wrote %v, want %v", got, want)
	}
}

func TestSpecOutputInstances(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "web/yak.pkg", `package: {name: web}
hooks: {context: missing.yak, outputs: outputs.yak}
dependencies: [{name: db, source: ../db}]
`)
	write(t, dir, "web/outputs.yak", `[
  {dependency: "db", context: {id: id}, output: "instances/\(id)"}
  for id in $$.ids
]`)
	write(t, dir, "db/yak.pkg", "package: {name: db}\nhooks: {context: missing.yak}\n")
	write(t, dir, "db/app.yak", "id: $$.id\n")
	spec := write(t, dir, "release.yakspec", `skipPackageContext: true
context: {ids: [1, 2]}
packages: [{source: "web"}]
`)
	if _, err := run(t, "spec", "render", spec); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"web/instances/1/app.yaml": "id: 1\n", "web/instances/2/app.yaml": "id: 2\n"}
	if got := readAll(t, filepath.Join(dir, "build")); !maps.Equal(got, want) {
		t.Errorf("wrote %v, want %v", got, want)
	}
}

func TestEmptyOutputs(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "yak.pkg", "package: {name: app}\nhooks: {outputs: _outputs.yak}\n")
	write(t, dir, "bad.yak", "fail(\"unused\")\n")
	out := filepath.Join(dir, "build")
	for _, plan := range []string{"[]", "[null, if false then {dependency: \"missing\"}]"} {
		write(t, dir, "_outputs.yak", plan)
		if _, err := run(t, "render", dir, "--output-dir", out, "--keep-null-documents", "-f", "json"); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(out); !os.IsNotExist(err) {
			t.Fatal("empty plan created output")
		}
	}
}

func TestDiscoveredPackageOutputs(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "yak.pkg", "package: {name: web}\nhooks: {context: _context.yak}\n")
	write(t, dir, "_context.yak", `id: 1`)
	write(t, dir, "_ordinary.yak", `id: $$.id`)
	write(t, dir, "lib/yak.pkg", "package: {name: lib}\n")
	write(t, dir, "lib/helpers.yakl", `id: 3`)
	write(t, dir, "nested/yak.pkg", "package: {name: sub}\nhooks: {outputs: choose.yak}\n")
	write(t, dir, "nested/choose.yak", `[{template: "a.yak", output: "b.yaml"}]`)
	write(t, dir, "nested/a.yak", `id: $$.id`)
	write(t, dir, "nested/bad.yak", `fail("not selected")`)
	ctx := write(t, dir, "config.yaml", "id: 2\n")
	out := filepath.Join(t.TempDir(), "build")
	if _, err := run(t, "render", dir, "-c", ctx, "--output-dir", out); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"_ordinary.yaml": "id: 1\n", "nested/b.yaml": "id: 2\n"}
	if got := readAll(t, out); !maps.Equal(got, want) {
		t.Errorf("wrote %v, want %v", got, want)
	}
}

func TestRemoteOutputPlan(t *testing.T) {
	repo := t.TempDir()
	write(t, repo, "yak.pkg", "package: {name: app}\nhooks: {outputs: _outputs.yak}\n")
	write(t, repo, "_outputs.yak", `[{template: "app.yak", output: "service.yaml"}]`)
	write(t, repo, "app.yak", `enabled: true`)
	write(t, repo, "other.yak", `fail("not selected")`)
	ref := gitPackage(t, repo)
	out := filepath.Join(t.TempDir(), "build")
	if _, err := run(t, "render", ref, "--output-dir", out); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"service.yaml": "enabled: true\n"}
	if got := readAll(t, out); !maps.Equal(got, want) {
		t.Errorf("wrote %v, want %v", got, want)
	}

	dir := t.TempDir()
	t.Chdir(dir)
	write(t, dir, "yak.pkg", `package: {name: web}
hooks: {outputs: _outputs.yak}
dependencies:
  - name: backend
    source: git+file://`+filepath.ToSlash(repo)+`
    version: "^1.0.0"
`)
	write(t, dir, "_outputs.yak", `[{dependency: "backend"}]`)
	if _, err := run(t, "render", ".", "-O"); err == nil || !strings.Contains(err.Error(), "run yak sync") {
		t.Fatalf("unvendored dependency: %v", err)
	}
	if _, err := run(t, "sync"); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, "render", ".", "-O"); err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, filepath.Join(dir, "backend")); !maps.Equal(got, want) {
		t.Errorf("vendored package wrote %v, want %v", got, want)
	}
}

func TestOutputsProtectSources(t *testing.T) {
	for _, tc := range []struct{ output, dir string }{
		{"app.yak", ""},
		{"unused.yak", "sub"},
		{".hooks/context.yak", ""},
		{".hooks/outputs.yak", ""},
	} {
		t.Run(tc.output, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			write(t, dir, "yak.pkg", `package: {name: app}
hooks: {context: .hooks/context.yak, outputs: .hooks/outputs.yak}
`)
			write(t, dir, ".hooks/context.yak", `n: 1`)
			write(t, dir, ".hooks/outputs.yak", `[
  {template: "app.yak"},
  {template: "app.yak", output: "`+tc.output+`"}
]`)
			write(t, dir, "app.yak", `n: $$.n`)
			write(t, dir, "sub/unused.yak", `fail("unused")`)
			before := readAll(t, dir)
			args := []string{"render", ".", "-O"}
			if tc.dir != "" {
				args = []string{"render", ".", "--output-dir", filepath.Join(dir, tc.dir)}
			}
			if _, err := run(t, args...); err == nil || !strings.Contains(err.Error(), "would overwrite") {
				t.Errorf("expected a source collision, got %v", err)
			}
			if got := readAll(t, dir); !maps.Equal(got, before) {
				t.Errorf("source collision changed files: %v", got)
			}
		})
	}
}

func TestOutputsRewriteNonSources(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	write(t, dir, "yak.pkg", "package: {name: app}\nhooks: {outputs: outputs.yak}\n")
	write(t, dir, "outputs.yak", `[{template: "app.yak", output: "app.yak"}]`)
	write(t, dir, "app.yak", `n: 1 + 1`)
	write(t, out, "app.yak", "previous\n")
	if _, err := run(t, "render", dir, "--output-dir", out); err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, out)["app.yak"]; got != "n: 2\n" {
		t.Errorf("rewritten output = %q", got)
	}
}

func TestInvalidOutputsWriteNothing(t *testing.T) {
	for _, tc := range []struct{ plan, want string }{
		{"{}", "must return a sequence"},
		{"null", "must return a sequence"},
		{"[]\n---\n[]", "more than one document"},
		{`["app.yak"]`, "mapping or null"},
		{`[{}]`, "one of template"},
		{`[{glob: "*", template: "app.yak"}]`, "only one"},
		{`[{other: true}]`, "unknown output key"},
		{`[{template: 1}]`, "nonempty string"},
		{`[{template: "app.yak", context: []}]`, "context must be a mapping"},
		{`[{template: "app.yak", output: "../bad"}]`, "relative path"},
		{`[{glob: "/tmp/*"}]`, "relative path"},
		{`[{glob: "["}]`, "malformed glob"},
		{`[{glob: "miss*"}]`, "matches no renderable"},
		{`[{template: "_outputs.yak"}]`, "not a renderable template"},
		{`[{template: "lib.yakl"}]`, "not a renderable template"},
		{`[{dependency: "lib"}]`, "module, not a package"},
		{`[{dependency: "unknown"}]`, "no dependency"},
		{`[{dependency: "x/../self"}]`, "no dependency"},
		{`[{template: "app.yak"}, {dependency: "self"}]`, "rendering cycle"},
		{`[{template: "app.yak"}, {glob: "**/*.yak"}]`, "would both write"},
		{`[{template: "app.yak"}, {template: "app.yak", output: "app.yaml/b"}]`, "both a file and a directory"},
	} {
		t.Run(tc.plan, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "yak.pkg", `package: {name: app}
hooks: {outputs: _outputs.yak}
dependencies: [{name: self, source: .}, {name: lib, source: lib.yakl}]
`)
			write(t, dir, "_outputs.yak", tc.plan)
			write(t, dir, "app.yak", "ok: true\n")
			write(t, dir, "lib.yakl", "n: 1\n")
			out := filepath.Join(dir, "build")
			if _, err := run(t, "render", dir, "--output-dir", out); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Fatal("invalid plan wrote output")
			}
		})
	}
}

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

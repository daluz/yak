package cli_test

import (
	"bytes"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daluz/yak/internal/cli"
)

// run executes the CLI with the given arguments and returns its stdout.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd := cli.NewRootCommand()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func write(t *testing.T, dir, name, contents string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRenderWritesToStdout(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "name: \"web\"\nalias: .name\n")

	out, err := run(t, "render", tmpl)
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	want := "name: web\nalias: web\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

func TestRenderMergesContextFlags(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "name: $$.name\ntier: $$.tier\n")
	first := write(t, dir, "one.yaml", "name: base\ntier: base\n")
	second := write(t, dir, "two.yaml", "tier: override\n")

	out, err := run(t, "render", tmpl, "-c", first, "-c", second)
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	want := "name: base\ntier: override\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

func TestRenderAcceptsJSONContext(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "name: $$.name\ntier: $$.tier\n")
	yamlCtx := write(t, dir, "one.yaml", "name: base\ntier: base\n")
	jsonCtx := write(t, dir, "two.json", `{"tier": "override"}`)

	out, err := run(t, "render", tmpl, "-c", yamlCtx, "-c", jsonCtx)
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	want := "name: base\ntier: override\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

func TestRenderIsStrictByDefault(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "import std.random\nn: random.randint(1, 1)\n")

	if _, err := run(t, "render", tmpl); err == nil || !strings.Contains(err.Error(), "--strict=false") {
		t.Errorf("error = %v, want strict mode to refuse std.random", err)
	}
	out, err := run(t, "render", tmpl, "--strict=false")
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if out != "n: 1\n" {
		t.Errorf("stdout = %q, want %q", out, "n: 1\n")
	}
}

func TestRenderSkipChecksKeepsDefaults(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "schema $$ =\n  env: \"dev\" | \"prod\"\n"+
		"schema Port =\n  name: string\n  number: integer if (n) => n > 0\n  protocol: string = \"TCP\"\n"+
		"port: !Port {number: -1, extra: true}\nenv: $$.env\n")
	ctx := write(t, dir, "qa.yaml", "env: qa\n")

	if _, err := run(t, "render", tmpl, "-c", ctx); err == nil {
		t.Fatal("render succeeded, want the context to be refused")
	}
	out, err := run(t, "render", tmpl, "-c", ctx, "--skip-schema-checks")
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	want := "port:\n  number: -1\n  extra: true\n  protocol: TCP\nenv: qa\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

func TestSchemaCheckReadsLibrariesBeneathADirectory(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "app.yak", "schema Port = {name: string}\nport: !Port {name: \"http\"}\n")
	write(t, dir, "lib/k8s.yakl", "schema Deployment =\n  image: strng\n")

	if _, err := run(t, "schema", "check", filepath.Join(dir, "app.yak")); err != nil {
		t.Fatalf("checking the template returned error: %v", err)
	}
	_, err := run(t, "schema", "check", dir)
	if err == nil || !strings.Contains(err.Error(), `k8s.yakl:2:10: no schema or type "strng" is in scope`) {
		t.Errorf("error = %v, want the library's unknown type", err)
	}
}

func TestFmtWritesToStdout(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "a:\n    b: [ 1,2 ]\n")

	out, err := run(t, "fmt", tmpl)
	if err != nil {
		t.Fatal(err)
	}
	if want := "a:\n  b: [1, 2]\n"; out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestFmtListsAndRewritesADirectory(t *testing.T) {
	dir := t.TempDir()
	messy := write(t, dir, "app.yak", "a:    1\n")
	tidy := write(t, dir, "lib/tidy.yakl", "a: 1\n")
	write(t, dir, "bad.yak", "a: [1\n")

	out, err := run(t, "fmt", "-l", "-w", dir)
	if err == nil || !strings.Contains(err.Error(), "bad.yak:1:4") {
		t.Errorf("error = %v, want the file that does not parse", err)
	}
	if out != messy+"\n" {
		t.Errorf("listed %q, want only %s", out, messy)
	}
	for path, want := range map[string]string{messy: "a: 1\n", tidy: "a: 1\n"} {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("%s holds %q, want %q", path, got, want)
		}
	}
}

func TestSchemaImportWritesALibraryTemplatesCanTag(t *testing.T) {
	dir := t.TempDir()
	crd := write(t, dir, "widgets.yaml", `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: widgets.example.com}
spec:
  group: example.com
  names: {kind: Widget}
  versions:
    - name: v1
      served: true
      schema:
        openAPIV3Schema:
          type: object
          properties:
            spec:
              type: object
              properties:
                size: {type: integer, minimum: 1, default: 2}
                owner: {type: string, format: email}
`)
	lib := filepath.Join(dir, "lib", "widgets.yakl")
	if err := os.MkdirAll(filepath.Dir(lib), 0o755); err != nil {
		t.Fatal(err)
	}

	out, err := run(t, "schema", "import", crd, "-o", lib)
	if err != nil {
		t.Fatalf("schema import returned error: %v", err)
	}
	if want := "yak: warning: " + crd + `: WidgetV1.spec.owner: "format" is not imported` + "\n"; out != want {
		t.Errorf("output = %q, want only the warning %q", out, want)
	}
	tmpl := write(t, dir, "app.yak", "import lib.widgets\nweb: !widgets.WidgetV1 {spec: {owner: \"me\"}}\n")
	out, err = run(t, "render", tmpl)
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if want := "web:\n  spec:\n    owner: me\n    size: 2\n  apiVersion: example.com/v1\n  kind: Widget\n"; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	bad := write(t, dir, "bad.yak", "import lib.widgets\nweb: !widgets.WidgetV1 {spec: {size: 0}}\n")
	if _, err := run(t, "render", bad); err == nil || !strings.Contains(err.Error(), `field "spec.size" of schema "WidgetV1" is rejected`) {
		t.Errorf("error = %v, want the minimum to refuse a size of 0", err)
	}
}

func TestSchemaImportFormat(t *testing.T) {
	dir := t.TempDir()
	deploy := write(t, dir, "deploy.yaml", "apiVersion: apps/v1\nkind: Deployment\n")

	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "deploy.yaml: cannot tell its format; give --format (crd, jsonschema, openapi)"},
		{[]string{"--format", "crd"}, "found no CustomResourceDefinition in " + deploy},
		{[]string{"--format", "xml"}, `unknown input format "xml"; known formats: crd, jsonschema, openapi`},
	} {
		_, err := run(t, append([]string{"schema", "import", deploy}, tc.args...)...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("schema import %v: error = %v, want it to contain %q", tc.args, err, tc.want)
		}
	}
}

func TestRenderWritesToFile(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "name: \"web\"\n")
	dest := filepath.Join(dir, "out.yaml")

	out, err := run(t, "render", tmpl, "-o", dest)
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if out != "" {
		t.Errorf("stdout = %q, want it to be empty when -o is used", out)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "name: web\n" {
		t.Errorf("file contents = %q, want %q", got, "name: web\n")
	}
}

func TestRenderLeavesOutputFileAloneOnFailure(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "broken.yak", "a: .missing\n")
	dest := write(t, dir, "out.yaml", "previous contents\n")

	if _, err := run(t, "render", tmpl, "-o", dest); err == nil {
		t.Fatal("expected an error")
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "previous contents\n" {
		t.Errorf("output file was modified: %q", got)
	}
}

func TestRenderRequiresOneArgument(t *testing.T) {
	if _, err := run(t, "render"); err == nil {
		t.Error("expected an error when no template is given")
	}
}

func TestRenderErrorMentionsPosition(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "broken.yak", "a: 1\nb: yes\n")

	_, err := run(t, "render", tmpl)
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "broken.yak:2:4") {
		t.Errorf("error = %q, want it to point at broken.yak:2:4", err)
	}
}

func TestRenderFormatFlag(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "name: \"web\"\n")

	for _, tc := range []struct {
		format string
		want   string
	}{
		{"json", "{\n  \"name\": \"web\"\n}\n"},
		{"jsonl", "{\"name\":\"web\"}\n"},
		{"toml", "name = \"web\"\n"},
		{"jwcc", "{\n  \"name\": \"web\",\n}\n"},
		// jsoncc, hujson and json5 are other names for jwcc.
		{"jsoncc", "{\n  \"name\": \"web\",\n}\n"},
		{"hujson", "{\n  \"name\": \"web\",\n}\n"},
		{"json5", "{\n  \"name\": \"web\",\n}\n"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			out, err := run(t, "render", tmpl, "-f", tc.format)
			if err != nil {
				t.Fatalf("render returned error: %v", err)
			}
			if out != tc.want {
				t.Errorf("stdout = %q, want %q", out, tc.want)
			}
		})
	}
}

// TestWorkdirIsWhereYakRuns checks that "$workdir" is the directory yak was
// invoked from, not the template's.
func TestWorkdirIsWhereYakRuns(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	write(t, dir, "sub/app.yak", "workdir: $workdir\n")
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	out, err := run(t, "render", "sub/app.yak")
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if want := "workdir: " + wd + "\n"; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

// TestYakFormatIsCanonical checks that "$yak.format" names the format rather
// than the spelling that chose it.
func TestYakFormatIsCanonical(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "format: $yak.format\n")
	dest := filepath.Join(dir, "out.yml")

	for _, tc := range []struct {
		name string
		args []string
		// toFile marks a case that writes dest rather than stdout.
		toFile bool
		want   string
	}{
		{"default", nil, false, "format: yaml\n"},
		{"flag alias", []string{"-f", "hujson"}, false, "{\n  \"format\": \"jwcc\",\n}\n"},
		{"flag case", []string{"-f", "JSON"}, false, "{\n  \"format\": \"json\"\n}\n"},
		{"output extension", []string{"-o", dest}, true, "format: yaml\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := run(t, append([]string{"render", tmpl}, tc.args...)...)
			if err != nil {
				t.Fatalf("render returned error: %v", err)
			}
			if tc.toFile {
				got, err := os.ReadFile(dest)
				if err != nil {
					t.Fatal(err)
				}
				out = string(got)
			}
			if out != tc.want {
				t.Errorf("output = %q, want %q", out, tc.want)
			}
		})
	}
}

func TestRenderDropsNullDocuments(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "let unused = 1\n---\nname: \"web\"\n")

	out, err := run(t, "render", tmpl)
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if out != "name: web\n" {
		t.Errorf("stdout = %q, want the null document to be left out", out)
	}
}

func TestRenderKeepsNullDocumentsOnRequest(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "let unused = 1\n---\nname: \"web\"\n")

	out, err := run(t, "render", tmpl, "--keep-null-documents")
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if out != "null\n---\nname: web\n" {
		t.Errorf("stdout = %q, want the null document to be kept", out)
	}
}

func TestRenderRejectsUnknownFormat(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "name: \"web\"\n")

	_, err := run(t, "render", tmpl, "-f", "xml")
	if err == nil || !strings.Contains(err.Error(), `unknown output format "xml"`) {
		t.Errorf("error = %v, want a complaint about the format name", err)
	}
}

// TestRenderChoosesTheFormat checks the order in which the format is decided:
// -f, then the extension of -o, then the name of the template, then YAML.
func TestRenderChoosesTheFormat(t *testing.T) {
	const (
		toml = "name = \"web\"\n"
		json = "{\n  \"name\": \"web\"\n}\n"
		yaml = "name: web\n"
	)
	tests := []struct {
		name     string
		template string
		output   string
		args     []string
		want     string
	}{
		{"from the output file", "app.yak", "out.toml", nil, toml},
		{"the flag beats the output extension", "app.yak", "out.toml", []string{"-f", "json"}, json},
		{"YAML for an unknown extension", "app.yak", "out.txt", nil, yaml},
		{"from the template name", "app.toml.yak", "", nil, toml},
		{"the output extension beats the template name", "app.toml.yak", "out.json", nil, json},
		{"the template name holds for an unknown extension", "app.toml.yak", "out.txt", nil, toml},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			args := append([]string{"render", write(t, dir, tc.template, "name: \"web\"\n")}, tc.args...)
			if tc.output != "" {
				args = append(args, "-o", filepath.Join(dir, tc.output))
			}
			got, err := run(t, args...)
			if err != nil {
				t.Fatalf("render returned error: %v", err)
			}
			if tc.output != "" {
				data, err := os.ReadFile(filepath.Join(dir, tc.output))
				if err != nil {
					t.Fatal(err)
				}
				got = string(data)
			}
			if got != tc.want {
				t.Errorf("rendered %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRenderAutomaticOutput(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.toml.yak", "name: \"web\"\n")

	out, err := run(t, "render", tmpl, "-O")
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if out != "" {
		t.Errorf("stdout = %q, want it to be empty when -O is used", out)
	}
	got, err := os.ReadFile(filepath.Join(dir, "app.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "name = \"web\"\n" {
		t.Errorf("file contents = %q, want TOML", got)
	}
}

func TestRenderAutomaticOutputNamesTheFormat(t *testing.T) {
	for _, tc := range []struct {
		template string
		args     []string
		want     string
	}{
		{"app.yak", nil, "app.yaml"},
		{"app.toml.yak", nil, "app.toml"},
		{"app.yml.yak", nil, "app.yaml"},
		{"app.toml.yak", []string{"-f", "json"}, "app.json"},
	} {
		t.Run(tc.template+strings.Join(tc.args, " "), func(t *testing.T) {
			dir := t.TempDir()
			tmpl := write(t, dir, tc.template, "name: \"web\"\n")
			args := append([]string{"render", tmpl, "-O"}, tc.args...)

			if _, err := run(t, args...); err != nil {
				t.Fatalf("render returned error: %v", err)
			}
			if _, err := os.Stat(filepath.Join(dir, tc.want)); err != nil {
				t.Errorf("want %s to have been written: %v", tc.want, err)
			}
		})
	}
}

func TestRenderAutomaticOutputRejectsStandardInput(t *testing.T) {
	_, err := run(t, "render", "-", "-O")
	if err == nil || !strings.Contains(err.Error(), "--automatic-output needs a .yak template") {
		t.Errorf("error = %v, want a complaint about the template name", err)
	}
}

func TestRenderRejectsOutputAndAutomaticOutputTogether(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "name: \"web\"\n")

	if _, err := run(t, "render", tmpl, "-O", "-o", filepath.Join(dir, "out.yaml")); err == nil {
		t.Error("expected an error when both -o and -O are given")
	}
}

func TestRenderOutputDirCreatesTheDirectory(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.toml.yak", "name: \"web\"\n")
	outDir := filepath.Join(dir, "build", "nested")

	if _, err := run(t, "render", tmpl, "-O", "--output-dir", outDir); err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(outDir, "app.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "name = \"web\"\n" {
		t.Errorf("file contents = %q, want TOML", got)
	}
}

func TestRenderOutputDirJoinsTheOutputPath(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	write(t, dir, "app.yak", "name: \"web\"\n")

	if _, err := run(t, "render", "app.yak", "-o", "sub/out.json", "--output-dir", "build"); err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "build", "sub", "out.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "{\n  \"name\": \"web\"\n}\n" {
		t.Errorf("file contents = %q, want JSON", got)
	}
}

func TestRenderOutputDirRejectsAnAbsoluteOutput(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "name: \"web\"\n")

	_, err := run(t, "render", tmpl, "-o", filepath.Join(dir, "out.yaml"), "--output-dir", dir)
	if err == nil || !strings.Contains(err.Error(), "absolute path") {
		t.Errorf("error = %v, want a complaint about the absolute output path", err)
	}
}

func TestRenderOutputDirNeedsAnOutputFile(t *testing.T) {
	dir := t.TempDir()
	tmpl := write(t, dir, "app.yak", "name: \"web\"\n")

	_, err := run(t, "render", tmpl, "--output-dir", dir)
	if err == nil || !strings.Contains(err.Error(), "--output-dir needs") {
		t.Errorf("error = %v, want a complaint about the missing output file", err)
	}
}

// project writes a package holding two templates, a library they import,
// and a hidden template that a directory leaves out.
func project(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "yak.pkg", "package:\n  name: web\n")
	write(t, dir, "lib/names.yakl", "app:: \"web\"\n")
	write(t, dir, "app.yak", "import lib.names\nname: names.app\n")
	write(t, dir, "deploy/svc.toml.yak", "import lib.names\nservice: names.app\n")
	write(t, dir, ".hidden/skip.yak", "skipped: true\n")
	return dir
}

func TestRenderDirectoryIntoOutputDir(t *testing.T) {
	dir := project(t)
	out := filepath.Join(t.TempDir(), "build")

	if _, err := run(t, "render", dir, "--output-dir", out); err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	for name, want := range map[string]string{
		"app.yaml":        "name: web\n",
		"deploy/svc.toml": "service = \"web\"\n",
	} {
		got, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"lib", ".hidden"} {
		if _, err := os.Stat(filepath.Join(out, name)); err == nil {
			t.Errorf("%s was written, want it left out", name)
		}
	}
}

func TestRenderDirectoryBesideTemplates(t *testing.T) {
	dir := project(t)

	if _, err := run(t, "render", dir, "-O", "-f", "json"); err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	for _, name := range []string{"app.json", "deploy/svc.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("want %s to have been written: %v", name, err)
		}
	}
}

func TestRenderDirectoryNeedsAnOutputDirectory(t *testing.T) {
	dir := project(t)

	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "give --output-dir or --automatic-output"},
		{[]string{"-o", filepath.Join(dir, "out.yaml")}, "--output names one file"},
	} {
		_, err := run(t, append([]string{"render", dir}, tc.args...)...)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("render %v: error = %v, want it to contain %q", tc.args, err, tc.want)
		}
	}
}

func TestRenderDirectoryRefusesTwoTemplatesWritingOneFile(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "app.yak", "a: 1\n")
	write(t, dir, "app.yaml.yak", "a: 2\n")

	_, err := run(t, "render", dir, "-O")
	if err == nil || !strings.Contains(err.Error(), "would both write") {
		t.Errorf("error = %v, want a complaint about the shared output file", err)
	}
}

func TestRenderDirectoryWritesNothingOnFailure(t *testing.T) {
	dir := project(t)
	write(t, dir, "zz-broken.yak", "a: .missing\n")
	out := filepath.Join(t.TempDir(), "build")

	if _, err := run(t, "render", dir, "--output-dir", out); err == nil {
		t.Fatal("expected an error")
	}
	if _, err := os.Stat(out); err == nil {
		t.Error("the output directory was written, want nothing written")
	}
}

func TestRenderDirectoryWithoutTemplates(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "lib.yakl", "a: 1\n")

	_, err := run(t, "render", dir, "-O")
	if err == nil || !strings.Contains(err.Error(), "no .yak templates") {
		t.Errorf("error = %v, want a complaint about the missing templates", err)
	}
}

func TestRenderRefusesALibrary(t *testing.T) {
	dir := project(t)

	_, err := run(t, "render", filepath.Join(dir, "lib", "names.yakl"))
	if err == nil || !strings.Contains(err.Error(), "is a library, which can be imported but not rendered") {
		t.Errorf("error = %v, want a library to be refused", err)
	}
}

func TestRenderDirectorySkipsTheVendorDirectory(t *testing.T) {
	dir := project(t)
	write(t, dir, "vendor/example.com/acme/lib/demo.yak", "demo: true\n")
	write(t, dir, "deploy/vendor/kept.yak", "kept: true\n")
	out := filepath.Join(t.TempDir(), "build")

	if _, err := run(t, "render", dir, "--output-dir", out); err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "vendor")); err == nil {
		t.Error("the package's vendor directory was rendered")
	}
	if _, err := os.Stat(filepath.Join(out, "deploy", "vendor", "kept.yaml")); err != nil {
		t.Errorf("a vendor directory outside the package root was skipped: %v", err)
	}
}

func TestRenderPackageRendersOnlyItsOwnTemplates(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "app/yak.pkg", "package:\n  name: app\ndependencies:\n  - {name: web, source: ../web}\n  - {name: base, source: ../base.yak}\n")
	write(t, dir, "app/app.yak", "import web.service\nname: service.name\n")
	write(t, dir, "app/deploy/d.yak", "d: true\n")
	write(t, dir, "app/local/yak.pkg", "package:\n  name: local\n")
	write(t, dir, "app/local/l.yak", "local: true\n")
	write(t, dir, "web/yak.pkg", "package:\n  name: web\n")
	write(t, dir, "web/service.yak", "name: \"web\"\n")
	write(t, dir, "base.yak", "base: true\n")
	out := filepath.Join(dir, "out")

	if _, err := run(t, "render", filepath.Join(dir, "app"), "--output-dir", out); err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	want := map[string]string{
		"app.yaml":      "name: web\n",
		"deploy/d.yaml": "d: true\n",
		"local/l.yaml":  "local: true\n",
	}
	if got := readAll(t, out); !maps.Equal(got, want) {
		t.Errorf("wrote %v, want %v", got, want)
	}
}

func TestRenderFlatVendorTree(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "root")
	const lib = "  - {name: lib, source: git+https://example.com/lib.git, version: ^1.0.0}\n"
	const manifest = `package: {name: root}
dependencies:
  - {name: sub, source: sub}
  - {name: shared, source: ../shared}
` + lib
	write(t, dir, "yak.pkg", manifest+"hooks: {outputs: outputs.yak}\n")
	write(t, dir, "outputs.yak", "- dependency: \"sub\"\n- dependency: \"shared\"\n")
	main := write(t, dir, "main.yak", "import {a = sub.app, b = shared.app}\nsub: a.v\nshared: b.v\n")
	for _, name := range []string{"sub", "../shared"} {
		write(t, dir, name+"/yak.pkg", "package: {name: app}\nhooks: {outputs: outputs.yak}\ndependencies:\n"+lib)
		write(t, dir, name+"/outputs.yak", "- template: \"app.yak\"\n- dependency: \"lib\"\n")
		write(t, dir, name+"/app.yak", "import lib.info\nv: info.v\n")
	}
	for name, version := range map[string]string{".": "v1.1.0", "sub": "v1.0.0", "../shared": "v1.2.0"} {
		lock := "packages:\n  example.com/lib: {source: https://example.com/lib.git, version: " + version + ", commit: " + version + ", hash: h}\n"
		write(t, dir, name+"/yak.lock", lock)
		write(t, dir, name+"/vendor/yak.lock", lock)
		write(t, dir, name+"/vendor/example.com/lib/yak.pkg", "package: {name: lib}\n")
		write(t, dir, name+"/vendor/example.com/lib/info.yak", "v: \""+version+"\"\n")
	}

	for _, flags := range [][]string{nil, {"--skip-package-context"}} {
		got, err := run(t, append([]string{"render", main}, flags...)...)
		if err != nil || got != "sub: v1.1.0\nshared: v1.2.0\n" {
			t.Errorf("imports %v: got %q, %v", flags, got, err)
		}
		out := t.TempDir()
		if _, err := run(t, append([]string{"render", dir, "--output-dir", out}, flags...)...); err != nil {
			t.Fatal(err)
		}
		want := map[string]string{
			"sub/app.yaml":         "v: v1.1.0\n",
			"sub/lib/info.yaml":    "v: v1.1.0\n",
			"shared/app.yaml":      "v: v1.2.0\n",
			"shared/lib/info.yaml": "v: v1.2.0\n",
		}
		if got := readAll(t, out); !maps.Equal(got, want) {
			t.Errorf("output plan %v: wrote %v, want %v", flags, got, want)
		}
	}
	got, err := run(t, "render", filepath.Join(dir, "sub", "app.yak"))
	if err != nil || got != "v: v1.0.0\n" {
		t.Errorf("direct render: got %q, %v", got, err)
	}
	write(t, dir, "yak.pkg", manifest)
	out := t.TempDir()
	if _, err := run(t, "render", dir, "--output-dir", out); err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, out)["sub/app.yaml"]; got != "v: v1.1.0\n" {
		t.Errorf("discovered subpackage: got %q, want the root version", got)
	}
}

// contextPackage writes a package whose context file layers defaults.yaml and,
// for production, prod.yaml beneath the context files the rendering is given.
func contextPackage(t *testing.T) string {
	dir := t.TempDir()
	write(t, dir, "yak.pkg", "package:\n  name: web\n  context: context.yak\n")
	write(t, dir, "defaults.yaml", "name: web\nreplicas: 1\nregion: us\n")
	write(t, dir, "prod.yaml", "replicas: 5\n")
	write(t, dir, "context.yak", `import { std.files, std.yaml }

let load = (f) => yaml.decode(files.read(f))
let env = $$?.env ?? "dev"

<<: load("defaults.yaml") << (if env == "prod" then load("prod.yaml") else {}) << $$
env: env
fullname: "\(env)-\(.name)"
secret:: "hidden"
`)
	return dir
}

func TestRenderEvaluatesThePackageContext(t *testing.T) {
	dir := contextPackage(t)
	tmpl := write(t, dir, "deploy/app.yak", "name: $$.fullname\nreplicas: $$.replicas\nregion: $$.region\nsecret: \"secret\" in $$\n")
	prod := write(t, t.TempDir(), "prod.yaml", "env: prod\nregion: eu\n")

	out, err := run(t, "render", tmpl, "-c", prod)
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if want := "name: prod-web\nreplicas: 5\nregion: eu\nsecret: false\n"; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	out, err = run(t, "render", tmpl, "-c", prod, "--skip-package-context")
	if err == nil {
		t.Fatalf("render with --skip-package-context succeeded with %q, want $$.fullname to be missing", out)
	}
}

func TestRenderReadsThePackageContextBackAsData(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "yak.pkg", "package:\n  name: web\n  context: context.yak\n")
	write(t, dir, "context.yak", "s: [\"true\", \"1\", \"null\", \"2024-01-01\", \"a\\nb\"]\nf: 1.0\nn: null\n")
	tmpl := write(t, dir, "app.yak", "import std.json\nv: json.encode($$)\n")

	out, err := run(t, "render", tmpl)
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if want := "v: '{\"s\":[\"true\",\"1\",\"null\",\"2024-01-01\",\"a\\nb\"],\"f\":1.0,\"n\":null}'\n"; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

func TestRenderChecksThePackageContextSchema(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "yak.pkg", "package:\n  name: web\n  context: context.yak\n")
	write(t, dir, "context.yak", "schema* $$ =\n  env: \"dev\" | \"prod\"\n\n<<: $$\n")
	tmpl := write(t, dir, "app.yak", "env: $$.env\n")
	qa := write(t, dir, "qa.yaml", "env: qa\n")

	if _, err := run(t, "render", tmpl, "-c", qa); err == nil || !strings.Contains(err.Error(), "context.yak") {
		t.Errorf("error = %v, want the context file's schema to refuse env", err)
	}
}

func TestRenderRefusesAPackageContextThatIsNoMapping(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "yak.pkg", "package:\n  name: web\n  context: context.yak\n")
	write(t, dir, "context.yak", "- 1\n")
	tmpl := write(t, dir, "app.yak", "a: 1\n")

	_, err := run(t, "render", tmpl)
	if err == nil || !strings.Contains(err.Error(), "must contain a mapping at the top level, found sequence") {
		t.Errorf("error = %v, want a refusal of the sequence", err)
	}
}

func TestRenderDirectoryLeavesOutThePackageContext(t *testing.T) {
	dir := contextPackage(t)
	write(t, dir, "app.yak", "name: $$.fullname\n")
	out := filepath.Join(t.TempDir(), "build")

	if _, err := run(t, "render", dir, "--output-dir", out); err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "context.yaml")); err == nil {
		t.Error("the package context file was rendered as an output")
	}
	got, err := os.ReadFile(filepath.Join(out, "app.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "name: dev-web\n"; string(got) != want {
		t.Errorf("app.yaml = %q, want %q", got, want)
	}
}

func TestRenderThePackageContextItself(t *testing.T) {
	dir := contextPackage(t)

	out, err := run(t, "render", filepath.Join(dir, "context.yak"))
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if want := "name: web\nreplicas: 1\nregion: us\nenv: dev\nfullname: dev-web\n"; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

// dependencyContextPackage writes a package web, whose context file counts
// the times it is evaluated, depending on a package lib, whose context file
// fills in a tier and whose module imports a module of web back.
func dependencyContextPackage(t *testing.T) string {
	dir := t.TempDir()
	write(t, dir, "web/yak.pkg", "package:\n  name: web\n  context: context.yak\ndependencies:\n  - name: lib\n    source: ../lib\n")
	write(t, dir, "web/context.yak", "<<: $$\nweb: ($$?.web ?? 0) + 1\n")
	write(t, dir, "web/names.yak", "web: $$?.web\ntier: $$?.tier\n")
	write(t, dir, "lib/yak.pkg", "package:\n  name: lib\n  context: context.yak\ndependencies:\n  - name: web\n    source: ../web\n")
	write(t, dir, "lib/context.yak", "tier: \"gold\"\n<<: $$\n")
	write(t, dir, "lib/info.yak", "import web.names\ntier: $$.tier\nback: names\n")
	return write(t, dir, "web/app.yak", "import lib.info\ninfo: info\ncontext: $$\n")
}

func TestRenderEvaluatesTheContextOfADependency(t *testing.T) {
	tmpl := dependencyContextPackage(t)

	out, err := run(t, "render", tmpl)
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	want := "info:\n  tier: gold\n  back:\n    web: 1\n    tier: null\ncontext:\n  web: 1\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

func TestImportCycleThroughPackagesWithoutContextHooks(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "web/yak.pkg", `package: {name: web}
dependencies: [{name: mid, source: ../mid}, {name: lib, source: ../lib}]
`)
	write(t, dir, "mid/yak.pkg", `package: {name: mid}
dependencies: [{name: lib, source: ../lib}]
`)
	write(t, dir, "lib/yak.pkg", `package: {name: lib}
hooks: {context: context.yak}
dependencies: [{name: web, source: ../web}, {name: mid, source: ../mid}]
`)
	write(t, dir, "web/names.yakl", "tier: $$.tier\n")
	write(t, dir, "mid/names.yakl", "tier: $$.tier\n")
	write(t, dir, "mid/pass.yakl", "import lib.info\nback: info\n")
	write(t, dir, "lib/context.yak", "tier: \"gold\"\n")
	write(t, dir, "lib/info.yakl", "import {web = web.names, mid = mid.names}\nweb: web.tier\nmid: mid.tier\n")
	tmpl := write(t, dir, "web/app.yak", "import {mid.pass, lib.info}\nviaMid: pass.back\ndirect: info\n")
	ctx := write(t, dir, "tier.yaml", "tier: silver\n")

	got, err := run(t, "render", tmpl, "-c", ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := "viaMid:\n  web: silver\n  mid: silver\ndirect:\n  web: silver\n  mid: gold\n"
	if got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

func TestRenderSkipsTheContextOfEveryPackage(t *testing.T) {
	tmpl := dependencyContextPackage(t)
	tier := write(t, t.TempDir(), "tier.yaml", "tier: silver\n")

	out, err := run(t, "render", tmpl, "-c", tier, "--skip-package-context")
	if err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	want := "info:\n  tier: silver\n  back:\n    web: null\n    tier: silver\ncontext:\n  tier: silver\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

func TestPackageAddAndRemove(t *testing.T) {
	dir := project(t)
	write(t, dir, "../shared/yak.pkg", "package:\n  name: shared\n")
	write(t, dir, "../base.yak", "region: \"eu\"\n")
	t.Chdir(filepath.Join(dir, "deploy"))

	for _, args := range [][]string{
		{"add", "../../shared"},
		{"pkg", "add", "../../base.yak", "--name", "settings"},
	} {
		if _, err := run(t, args...); err != nil {
			t.Fatalf("yak %s: %v", strings.Join(args, " "), err)
		}
	}
	want := "package:\n  name: web\ndependencies:\n  - name: shared\n    source: ../shared\n  - name: settings\n    source: ../base.yak\n"
	if got, _ := os.ReadFile(filepath.Join(dir, "yak.pkg")); string(got) != want {
		t.Errorf("yak.pkg = %q, want %q", got, want)
	}
	for _, args := range [][]string{{"remove", "shared"}, {"package", "remove", "settings"}} {
		if _, err := run(t, args...); err != nil {
			t.Fatalf("yak %s: %v", strings.Join(args, " "), err)
		}
	}
	want = "package:\n  name: web\ndependencies: []\n"
	if got, _ := os.ReadFile(filepath.Join(dir, "yak.pkg")); string(got) != want {
		t.Errorf("yak.pkg = %q, want %q", got, want)
	}
}

func TestPackageCommandsNeedAPackage(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"sync"}, {"add", "x"}, {"pkg", "remove", "x"}} {
		if _, err := run(t, args...); err == nil || !strings.Contains(err.Error(), "no yak.pkg in") {
			t.Errorf("yak %s: error = %v, want a complaint about the missing yak.pkg", strings.Join(args, " "), err)
		}
	}
}

func TestSyncNamesDependenciesOnlyWithUpdate(t *testing.T) {
	t.Chdir(project(t))
	if _, err := run(t, "sync", "lib"); err == nil || !strings.Contains(err.Error(), "only with --update") {
		t.Errorf("error = %v, want a complaint about the name", err)
	}
}

func TestRenderGitPackage(t *testing.T) {
	ref := gitPackage(t, project(t))
	out := filepath.Join(t.TempDir(), "build")

	if _, err := run(t, "render", ref, "-O"); err == nil || !strings.Contains(err.Error(), "give --output-dir") {
		t.Errorf("render -O: error = %v, want --output-dir asked for", err)
	}
	if _, err := run(t, "render", ref, "--output-dir", out); err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(out, "deploy", "svc.toml")); string(got) != "service = \"web\"\n" {
		t.Errorf("deploy/svc.toml = %q, want the template rendered", got)
	}
}

// gitPackage commits the package at repo to a git repository, tags it v1.0.0,
// and answers the reference that fetches it.
func gitPackage(t *testing.T, repo string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"add", "-A"},
		{"commit", "--quiet", "-m", "web"},
		{"tag", "v1.0.0"},
	} {
		cmd := exec.Command("git", append([]string{"-c", "user.name=yak", "-c", "user.email=yak@example.com",
			"-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return "git+file://" + filepath.ToSlash(repo) + "@v1.0.0"
}

// specPackages writes, beneath dir, the packages web and db that a spec
// file renders. web reads its context through a context file.
func specPackages(t *testing.T, dir string) {
	t.Helper()
	write(t, dir, "web/yak.pkg", "package:\n  name: web\n  context: context.yak\n")
	write(t, dir, "web/context.yak", "<<: $$\nfullname: \"\\($$.env)-web\"\n")
	write(t, dir, "web/service.yak", "name: $$.fullname\nreplicas: $$.replicas\n")
	write(t, dir, "web/deploy/app.yak", "app: $$.fullname\n")
	write(t, dir, "web/deploy/app.toml.yak", "region: $$.region\n")
	write(t, dir, "web/tests/smoke.yak", "smoke: true\n")
	write(t, dir, "db/yak.pkg", "package:\n  name: db\n")
	write(t, dir, "db/db.yak", "db: $$.env\nreplicas: $$.replicas\n")
	write(t, dir, "db/tests/db.yak", "test: true\n")
}

func readAll(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(root, path)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestRenderSpec(t *testing.T) {
	dir := t.TempDir()
	specPackages(t, dir)
	t.Setenv("YAK_TEST_ENV", "prod")
	spec := write(t, dir, "release.yakspec", `import std.env

spec: "yakspec/v1"
output: "build"
context:
  env: env.get("YAK_TEST_ENV")
  region: "eu"
  replicas: 2
packages:
  - source: "web"
    context:
      replicas: 4
  - source: "db"
`)

	if _, err := run(t, "spec", "render", spec); err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	want := map[string]string{
		"web/service.yaml":     "name: prod-web\nreplicas: 4\n",
		"web/deploy/app.yaml":  "app: prod-web\n",
		"web/deploy/app.toml":  "region = \"eu\"\n",
		"web/tests/smoke.yaml": "smoke: true\n",
		"db/db.yaml":           "db: prod\nreplicas: 2\n",
		"db/tests/db.yaml":     "test: true\n",
	}
	if got := readAll(t, filepath.Join(dir, "build")); !maps.Equal(got, want) {
		t.Errorf("wrote %v, want %v", got, want)
	}
}

func TestRenderSpecKeepsThePackagesStrict(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "web/yak.pkg", "package:\n  name: web\n")
	write(t, dir, "web/app.yak", "import std.env\nhome: env.get(\"HOME\")\n")
	strict := write(t, dir, "strict.yakspec", "packages: [{source: \"web\"}]\n")
	loose := write(t, dir, "loose.yakspec", "strict: false\npackages: [{source: \"web\"}]\n")

	if _, err := run(t, "spec", "render", strict); err == nil || !strings.Contains(err.Error(), "strict") {
		t.Errorf("error = %v, want std.env refused in strict mode", err)
	}
	if _, err := run(t, "spec", "render", loose); err != nil {
		t.Errorf("render with strict: false: %v", err)
	}
}

func TestRenderSpecRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, spec, want string
		args             []string
	}{
		{"a flag", "packages: [{source: \"web\"}]\n", "unknown shorthand flag: 'c'", []string{"-c", "ctx.yaml"}},
		{"two packages of one name", "packages: [{source: \"web\"}, {source: \"other\"}]\n", "would both write", nil},
		{"a source that is no package", "packages: [{source: \"lib\"}]\n", "is not a package", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "web/yak.pkg", "package:\n  name: web\n")
			write(t, dir, "web/app.yak", "a: 1\n")
			write(t, dir, "other/yak.pkg", "package:\n  name: web\n")
			write(t, dir, "other/app.yak", "b: 1\n")
			write(t, dir, "lib/app.yak", "a: 1\n")
			spec := write(t, dir, "release.yakspec", tc.spec)

			_, err := run(t, append([]string{"spec", "render", spec}, tc.args...)...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to mention %q", err, tc.want)
			}
			if _, err := os.Stat(filepath.Join(dir, "build")); err == nil {
				t.Error("an output was written")
			}
		})
	}
}

func TestRenderSpecFetchesARemotePackage(t *testing.T) {
	ref := gitPackage(t, project(t))
	dir := t.TempDir()
	spec := write(t, dir, "release.yakspec", "output: \"build\"\npackages:\n  - source: \""+ref+"\"\n")

	if _, err := run(t, "spec", "render", spec); err != nil {
		t.Fatalf("render returned error: %v", err)
	}
	got := readAll(t, filepath.Join(dir, "build"))
	if got["web/app.yaml"] != "name: web\n" || got["web/deploy/svc.toml"] != "service = \"web\"\n" {
		t.Errorf("wrote %v, want web/app.yaml and web/deploy/svc.toml", got)
	}
}

func TestRenderPointsASpecFileToSpecRender(t *testing.T) {
	spec := write(t, t.TempDir(), "release.yakspec", "packages: [{source: \"web\"}]\n")
	if _, err := run(t, "render", spec); err == nil || !strings.Contains(err.Error(), "render it with yak spec render") {
		t.Errorf("error = %v, want yak spec render named", err)
	}
	if _, err := run(t, "spec", "render", filepath.Join(t.TempDir(), "app.yak")); err == nil || !strings.Contains(err.Error(), "is not a .yakspec spec file") {
		t.Errorf("error = %v, want the template refused", err)
	}
}

func TestSpecInitThenRender(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	write(t, dir, "web/yak.pkg", "package:\n  name: web\n")
	write(t, dir, "web/app.yak", "env: $$.env\n")

	if _, err := run(t, "spec", "init"); err != nil {
		t.Fatalf("yak spec init: %v", err)
	}
	if _, err := run(t, "spec", "init"); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("a second yak spec init: error = %v, want the file kept", err)
	}
	if _, err := run(t, "spec", "render", "release.yakspec"); err != nil {
		t.Fatalf("yak spec render: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "build", "web", "app.yaml")); string(got) != "env: dev\n" {
		t.Errorf("build/web/app.yaml = %q, want the example's context rendered", got)
	}
}

func TestSpecInitRefusesAPackage(t *testing.T) {
	dir := project(t)
	if _, err := run(t, "spec", "init", filepath.Join(dir, "deploy", "release.yakspec")); err == nil || !strings.Contains(err.Error(), "cannot belong to one") {
		t.Errorf("error = %v, want the package refused", err)
	}
	if _, err := run(t, "spec", "init", filepath.Join(t.TempDir(), "release.yaml")); err == nil || !strings.Contains(err.Error(), "is not a .yakspec spec file") {
		t.Errorf("error = %v, want the extension refused", err)
	}
}

func TestInitThenBuild(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "web")
	if _, err := run(t, "package", "init", dir); err != nil {
		t.Fatalf("yak package init: %v", err)
	}
	if _, err := run(t, "package", "init", dir); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("yak package init again: error = %v, want a refusal", err)
	}
	t.Chdir(dir)
	if _, err := run(t, "pkg", "build"); err != nil {
		t.Fatalf("yak pkg build: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".yak", "oci", "index.json")); err != nil {
		t.Errorf("the build wrote no OCI layout: %v", err)
	}
	out := filepath.Join(t.TempDir(), "build")
	if _, err := run(t, "render", ".", "--output-dir", out); err != nil {
		t.Fatalf("render: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(out, "app.yaml")); string(got) != "app: web\n" {
		t.Errorf("app.yaml = %q, want the scaffolded template rendered", got)
	}
}

func TestRegistryCommandsTakePlainHTTP(t *testing.T) {
	for _, args := range [][]string{{"render"}, {"add"}, {"sync"}, {"remove"}, {"package", "push"}} {
		cmd, _, err := cli.NewRootCommand().Find(args)
		if err != nil {
			t.Fatal(err)
		}
		if cmd.Flags().Lookup("plain-http") == nil {
			t.Errorf("yak %s has no --plain-http", strings.Join(args, " "))
		}
	}
}

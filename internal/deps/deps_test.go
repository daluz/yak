package deps_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daluz/yak/internal/deps"
	"github.com/daluz/yak/internal/module"
)

// write writes files beneath dir.
func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, src := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	args = append([]string{"-c", "user.name=yak", "-c", "user.email=yak@example.com",
		"-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// repo creates a git repository holding files, tagged v1.0.0, and answers
// its directory.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	git(t, dir, "init", "--quiet")
	commit(t, dir, files)
	git(t, dir, "tag", "v1.0.0")
	return dir
}

// commit commits files to the repository at dir and answers the commit.
func commit(t *testing.T, dir string, files map[string]string) string {
	t.Helper()
	write(t, dir, files)
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "--quiet", "-m", "change")
	return git(t, dir, "rev-parse", "HEAD")
}

func source(dir, rest string) string {
	return "git+file://" + filepath.ToSlash(dir) + rest
}

func key(dir string) string {
	return strings.TrimPrefix(filepath.ToSlash(dir), "/")
}

// dep writes an entry of the dependencies of a yak.pkg, without a version
// when version is "".
func dep(name, source, version string) string {
	s := "  - name: " + name + "\n    source: " + source + "\n"
	if version != "" {
		s += "    version: " + version + "\n"
	}
	return s
}

// project writes a package named app with the given yak.pkg and reads it.
func project(t *testing.T, pkgfile string) *module.Package {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, map[string]string{module.PkgFile: pkgfile})
	return readPackage(t, dir)
}

func readPackage(t *testing.T, dir string) *module.Package {
	t.Helper()
	pkg, err := module.FindPackage(dir)
	if err != nil || pkg == nil {
		t.Fatalf("FindPackage(%s) = %v, %v", dir, pkg, err)
	}
	return pkg
}

func read(t *testing.T, path string) string {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

func TestRemoveRefusesInvalidPackageBeforeEditing(t *testing.T) {
	const header = "package: {name: app}\ndependencies:\n  - "
	pkg := project(t, header+"{name: lib, source: local}\n")
	for entry, want := range map[string]string{
		"{name: lib, source: local}\n---\npackage: {name: other}":                      "more than one document",
		"{name: lib, source: local}\n---":                                              "more than one document",
		"{name: lib, name: other, source: local}":                                      "dependencies[0].name is given twice",
		"{name: lib, source: local, source: other}":                                    "dependencies[0].source is given twice",
		"{name: lib, source: oci://example.com/lib, version: ^1.0.0, version: ^2.0.0}": "dependencies[0].version is given twice",
	} {
		src := header + entry + "\n"
		write(t, pkg.Root(), map[string]string{module.PkgFile: src})
		if err := deps.Remove(pkg, "lib", deps.Options{}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("remove from %q: error = %v, want it to contain %q", entry, err, want)
		}
		if got := read(t, pkg.Path); got != src {
			t.Errorf("remove changed %q to %q", src, got)
		}
	}
}

func TestSyncVendorsAndPins(t *testing.T) {
	lib := repo(t, map[string]string{"yak.pkg": "package:\n  name: lib\n", "labels.yakl": "team:: \"a\"\n"})
	v11 := commit(t, lib, map[string]string{"labels.yakl": "team:: \"b\"\n"})
	git(t, lib, "tag", "1.1.0")
	commit(t, lib, map[string]string{"labels.yakl": "team:: \"c\"\n"})
	git(t, lib, "tag", "v2.0.0")
	pkg := project(t, "package:\n  name: app\ndependencies:\n"+dep("lib", source(lib, ""), "^1.0.0"))

	if err := deps.Sync(pkg, deps.Options{}); err != nil {
		t.Fatal(err)
	}
	got, err := module.Resolve(filepath.Join(pkg.Root(), "app.yak"), []string{"lib", "labels"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(pkg.Root(), "vendor", filepath.FromSlash(key(lib)), "labels.yakl"); got != want {
		t.Errorf("Resolve(lib.labels) = %s, want %s", got, want)
	}
	lock := read(t, filepath.Join(pkg.Root(), module.LockFile))
	for _, want := range []string{key(lib) + ":", "version: 1.1.0", "commit: " + v11, "hash: sha256:"} {
		if !strings.Contains(lock, want) {
			t.Errorf("yak.lock does not hold %q:\n%s", want, lock)
		}
	}
	if got := read(t, filepath.Join(pkg.Root(), "vendor", ".gitignore")); got != "*\n" {
		t.Errorf("vendor/.gitignore = %q, want everything ignored", got)
	}
	if _, err := os.Stat(filepath.Join(pkg.Root(), "vendor", filepath.FromSlash(key(lib)), ".git")); err == nil {
		t.Error("the vendored package holds .git, want it left out")
	}
}

func TestSyncHonoursTheLock(t *testing.T) {
	lib := repo(t, map[string]string{"yak.pkg": "package:\n  name: lib\n", "x.yak": "v: 1\n"})
	first := git(t, lib, "rev-parse", "HEAD")
	pkg := project(t, "package:\n  name: app\ndependencies:\n"+dep("lib", source(lib, ""), "^1.0.0"))
	vendored := filepath.Join(pkg.Root(), "vendor", filepath.FromSlash(key(lib)), "x.yak")
	lockPath := filepath.Join(pkg.Root(), module.LockFile)

	if err := deps.Sync(pkg, deps.Options{}); err != nil {
		t.Fatal(err)
	}
	second := commit(t, lib, map[string]string{"x.yak": "v: 2\n"})
	git(t, lib, "tag", "v1.1.0")

	// A vendored copy that was changed or removed comes back as pinned.
	write(t, filepath.Dir(vendored), map[string]string{"x.yak": "tampered\n"})
	if err := deps.Sync(pkg, deps.Options{}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, vendored); got != "v: 1\n" {
		t.Errorf("after sync, x.yak = %q, want the pinned commit's", got)
	}
	if lock := read(t, lockPath); !strings.Contains(lock, first) {
		t.Errorf("yak.lock moved off %s:\n%s", first, lock)
	}

	if err := deps.Sync(pkg, deps.Options{Update: []string{"lib"}}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, vendored); got != "v: 2\n" {
		t.Errorf("after sync --update, x.yak = %q, want the new version's", got)
	}
	if lock := read(t, lockPath); !strings.Contains(lock, second) {
		t.Errorf("yak.lock does not pin %s:\n%s", second, lock)
	}

	// A version the yak.pkg no longer accepts is resolved again.
	write(t, pkg.Root(), map[string]string{module.PkgFile: "package:\n  name: app\ndependencies:\n" + dep("lib", source(lib, ""), "~1.0.0")})
	if err := deps.Sync(readPackage(t, pkg.Root()), deps.Options{}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, vendored); got != "v: 1\n" {
		t.Errorf("after narrowing the version, x.yak = %q, want v1.0.0's", got)
	}
}

func TestSyncRefusesALockThatDoesNotMatch(t *testing.T) {
	lib := repo(t, map[string]string{"yak.pkg": "package:\n  name: lib\n"})
	pkg := project(t, "package:\n  name: app\ndependencies:\n"+dep("lib", source(lib, ""), "^1.0.0"))
	if err := deps.Sync(pkg, deps.Options{}); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(pkg.Root(), module.LockFile)
	lock := read(t, lockPath)
	i := strings.Index(lock, "hash: ")
	j := i + strings.Index(lock[i:], "\n")
	write(t, pkg.Root(), map[string]string{module.LockFile: lock[:i] + "hash: sha256:00" + lock[j:]})

	err := deps.Sync(pkg, deps.Options{})
	if err == nil || !strings.Contains(err.Error(), "does not hold what yak.lock pinned") {
		t.Errorf("error = %v, want the content to be refused", err)
	}
}

func TestSyncVendorsDependenciesOfDependencies(t *testing.T) {
	util := repo(t, map[string]string{"yak.pkg": "package:\n  name: util\n", "y.yakl": "v:: 1\n"})
	mono := repo(t, map[string]string{
		"pkgs/lib/yak.pkg": "package:\n  name: lib\ndependencies:\n" + dep("util", source(util, ""), "^1.0.0"),
		"pkgs/lib/x.yakl":  "import util.y\nv:: y.v\n",
	})
	pkg := project(t, "package:\n  name: app\ndependencies:\n"+dep("lib", source(mono, "//pkgs/lib"), "^1.0.0"))

	if err := deps.Sync(pkg, deps.Options{}); err != nil {
		t.Fatal(err)
	}
	x, err := module.Resolve(filepath.Join(pkg.Root(), "app.yak"), []string{"lib", "x"})
	if err != nil {
		t.Fatal(err)
	}
	y, err := module.Resolve(x, []string{"util", "y"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(pkg.Root(), "vendor", filepath.FromSlash(key(util)), "y.yakl"); y != want {
		t.Errorf("Resolve(util.y) from lib = %s, want %s", y, want)
	}
}

func TestSyncWalksLocalPackages(t *testing.T) {
	util := repo(t, map[string]string{"yak.pkg": "package:\n  name: util\n", "y.yakl": "v:: 1\n"})
	pkg := project(t, "package:\n  name: app\ndependencies:\n"+dep("shared", "./shared", ""))
	write(t, pkg.Root(), map[string]string{
		"shared/yak.pkg": "package:\n  name: shared\ndependencies:\n" + dep("util", source(util, ""), "^1.0.0"),
	})

	if err := deps.Sync(pkg, deps.Options{}); err != nil {
		t.Fatal(err)
	}
	y, err := module.Resolve(filepath.Join(pkg.Root(), "shared", "x.yak"), []string{"util", "y"})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(pkg.Root(), "vendor", filepath.FromSlash(key(util)), "y.yakl"); y != want {
		t.Errorf("Resolve(util.y) from shared = %s, want %s", y, want)
	}
}

func TestSyncRefusesTwoSourcesOfOneRepository(t *testing.T) {
	lib := repo(t, map[string]string{"yak.pkg": "package:\n  name: lib\n"})
	pkg := project(t, "package:\n  name: app\ndependencies:\n"+
		dep("a", source(lib, ""), "^1.0.0")+dep("b", source(lib, ".git"), "^1.0.0"))

	err := deps.Sync(pkg, deps.Options{})
	if err == nil || !strings.Contains(err.Error(), "depend on one source of a repository") {
		t.Errorf("error = %v, want the two sources refused", err)
	}
}

func TestSyncRefusesAMissingDirectory(t *testing.T) {
	lib := repo(t, map[string]string{"yak.pkg": "package:\n  name: lib\n"})
	pkg := project(t, "package:\n  name: app\ndependencies:\n"+dep("lib", source(lib, "//nope"), "^1.0.0"))

	err := deps.Sync(pkg, deps.Options{})
	if err == nil || !strings.Contains(err.Error(), "holds no nope") {
		t.Errorf("error = %v, want the missing directory refused", err)
	}
}

// versions creates a git package named util tagged at each of tags.
func versions(t *testing.T, tags ...string) string {
	t.Helper()
	util := repo(t, map[string]string{"yak.pkg": "package:\n  name: util\n"})
	for _, tag := range tags {
		commit(t, util, map[string]string{"version.yak": "v: " + tag + "\n"})
		git(t, util, "tag", tag)
	}
	return util
}

func TestSyncPicksAVersionEveryDependentAccepts(t *testing.T) {
	util := versions(t, "v1.1.0", "v1.2.0", "v2.0.0")
	lib := repo(t, map[string]string{"yak.pkg": "package:\n  name: lib\ndependencies:\n" + dep("util", source(util, ""), "~1.1.0")})
	pkg := project(t, "package:\n  name: app\ndependencies:\n"+
		dep("lib", source(lib, ""), "^1.0.0")+dep("util", source(util, ""), "^1.0.0"))

	if err := deps.Sync(pkg, deps.Options{}); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(pkg.Root(), "vendor", filepath.FromSlash(key(util)), "version.yak")); got != "v: v1.1.0\n" {
		t.Errorf("vendored util holds %q, want v1.1.0, the highest both accept", got)
	}
}

func TestSyncDropsRequirementsOfDiscardedVersions(t *testing.T) {
	b := versions(t, "v1.1.0", "v2.0.0")
	for _, tc := range []struct{ name, spec, direct, want string }{
		{"different major", "^2.0.0", "", "v2.0.0"},
		{"wider range", "^1.0.0", "", "v1.1.0"},
		{"also direct", "^1.0.0", dep("b", source(b, ""), "^1.0.0"), "v1.1.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest := func(spec string) map[string]string {
				return map[string]string{"yak.pkg": "package: {name: a}\ndependencies:\n" + dep("b", source(b, ""), spec)}
			}
			a := repo(t, manifest(tc.spec))
			commit(t, a, manifest("~1.0.0"))
			git(t, a, "tag", "v1.1.0")
			z := repo(t, map[string]string{"yak.pkg": "package: {name: z}\ndependencies:\n" + dep("a", source(a, ""), "~1.0.0")})
			for _, alias := range []string{"a", "zz"} {
				pkg := project(t, "package: {name: app}\ndependencies:\n"+
					dep(alias, source(a, ""), "^1.0.0")+dep("z", source(z, ""), "^1.0.0")+tc.direct)
				if err := deps.Sync(pkg, deps.Options{}); err != nil {
					t.Fatalf("alias %s: %v", alias, err)
				}
				lock, err := module.ReadLock(filepath.Join(pkg.Root(), module.LockFile))
				if err != nil {
					t.Fatal(err)
				}
				for dir, want := range map[string]string{a: "v1.0.0", z: "v1.0.0", b: tc.want} {
					if got := lock[key(dir)].Version; got != want {
						t.Errorf("alias %s: %s pinned at %s, want %s", alias, dir, got, want)
					}
				}
			}
		})
	}
}

func TestSyncStopsWhenVersionsOscillate(t *testing.T) {
	lib := versions(t)
	commit(t, lib, map[string]string{"yak.pkg": "package: {name: util}\ndependencies:\n" + dep("self", source(lib, ""), "~1.0.0")})
	git(t, lib, "tag", "v1.1.0")
	pkg := project(t, "package: {name: app}\ndependencies:\n"+dep("lib", source(lib, ""), "^1.0.0"))
	if err := deps.Sync(pkg, deps.Options{}); err == nil || !strings.Contains(err.Error(), "do not converge") {
		t.Errorf("sync = %v, want conflicting version choices", err)
	}
}

func TestSyncRefusesVersionsNoneMeets(t *testing.T) {
	util := versions(t, "v2.0.0")
	lib := repo(t, map[string]string{"yak.pkg": "package:\n  name: lib\ndependencies:\n" + dep("util", source(util, ""), "^2.0.0")})
	pkg := project(t, "package:\n  name: app\ndependencies:\n"+
		dep("lib", source(lib, ""), "^1.0.0")+dep("util", source(util, ""), "^1.0.0"))

	err := deps.Sync(pkg, deps.Options{})
	if err == nil || !strings.Contains(err.Error(), "has no version that meets ^1.0.0 (by "+pkg.Path+") and ^2.0.0 (by ") {
		t.Errorf("error = %v, want the specs that none meets", err)
	}
}

func TestAddAndRemove(t *testing.T) {
	lib := versions(t, "v1.2.0", "v2.0.0-rc.1")
	pkg := project(t, "# The app.\npackage:\n  name: app # its name\n")
	write(t, pkg.Root(), map[string]string{
		"../shared/yak.pkg": "package:\n  name: shared\n",
		"../one.yakl":       "",
	})

	if err := deps.Add(pkg, source(lib, ""), "lib", "", deps.Options{}); err != nil {
		t.Fatal(err)
	}
	pkg = readPackage(t, pkg.Root())
	if err := deps.Add(pkg, filepath.Join(pkg.Root(), "..", "shared"), "", "", deps.Options{}); err != nil {
		t.Fatal(err)
	}
	pkg = readPackage(t, pkg.Root())
	if err := deps.Add(pkg, filepath.Join(pkg.Root(), "..", "one.yakl"), "first", "", deps.Options{}); err != nil {
		t.Fatal(err)
	}
	want := "# The app.\npackage:\n  name: app # its name\ndependencies:\n" +
		dep("lib", source(lib, ""), "^1.2.0") + dep("shared", "../shared", "") + dep("first", "../one.yakl", "")
	if got := read(t, pkg.Path); got != want {
		t.Errorf("yak.pkg after add:\n%s\nwant:\n%s", got, want)
	}
	if _, err := os.Stat(filepath.Join(pkg.Root(), module.LockFile)); err != nil {
		t.Errorf("adding a git package did not write yak.lock: %v", err)
	}

	pkg = readPackage(t, pkg.Root())
	for _, c := range []struct{ source, name, version, err string }{
		{filepath.Join(pkg.Root(), "..", "shared"), "", "", `already has a dependency "shared"`},
		{filepath.Join(pkg.Root(), "..", "shared"), "other", "^1.0.0", "has no version; leave --version out"},
		{source(lib, "@v1.2.0"), "other", "", `names "v1.2.0"; leave it out of the source and give --version`},
		{source(lib, ""), "other", "^3.0.0", "has no version that meets ^3.0.0"},
	} {
		if err := deps.Add(pkg, c.source, c.name, c.version, deps.Options{}); err == nil || !strings.Contains(err.Error(), c.err) {
			t.Errorf("Add(%s, %q, %q): error = %v, want %q", c.source, c.name, c.version, err, c.err)
		}
	}

	if err := deps.Remove(pkg, "lib", deps.Options{}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{module.LockFile, module.VendorDir} {
		if _, err := os.Stat(filepath.Join(pkg.Root(), name)); err == nil {
			t.Errorf("%s is still there after the last git package was removed", name)
		}
	}
	pkg = readPackage(t, pkg.Root())
	if err := deps.Remove(pkg, "nope", deps.Options{}); err == nil || !strings.Contains(err.Error(), `no dependency "nope"`) {
		t.Errorf("removing nope: error = %v, want a complaint", err)
	}
}

func TestAddLeavesYakPkgAloneOnFailure(t *testing.T) {
	plain := repo(t, map[string]string{"README": "not a package\n"})
	const pkgfile = "package:\n  name: app\n"
	pkg := project(t, pkgfile)

	err := deps.Add(pkg, source(plain, ""), "plain", "", deps.Options{})
	if err == nil || !strings.Contains(err.Error(), "is not a package") {
		t.Errorf("error = %v, want the repository refused", err)
	}
	if got := read(t, pkg.Path); got != pkgfile {
		t.Errorf("yak.pkg = %q, want it unchanged", got)
	}
	if _, err := os.Stat(filepath.Join(pkg.Root(), module.VendorDir, filepath.FromSlash(key(plain)))); err == nil {
		t.Error("the refused repository is still vendored")
	}
}

func TestFetchSyncsThePackage(t *testing.T) {
	util := repo(t, map[string]string{"yak.pkg": "package:\n  name: util\n"})
	app := repo(t, map[string]string{"web/yak.pkg": "package:\n  name: web\ndependencies:\n" + dep("util", source(util, ""), "^1.0.0")})
	src, err := module.ParseSource(source(app, "//web@main"))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := deps.Fetch(src, t.TempDir(), deps.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "vendor", filepath.FromSlash(key(util)), module.PkgFile)); err != nil {
		t.Errorf("the fetched package's dependencies were not vendored: %v", err)
	}
}

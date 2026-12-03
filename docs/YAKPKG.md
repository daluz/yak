# YakPkg files

<p align="center">
  <img src="assets/mascot.png" alt="yak's mascot, a shaggy brown yak" width="240">
</p>

A [package](SPEC.md#packages) is a directory with a `yak.pkg` file at its
root, which names the package and lists what it depends on. It is plain
YAML, not yak, and a key it does not know is an error.
[`yak package init`](CLI.md#yak-package-init) writes one, and
[`yak add`](CLI.md#yak-add) and [`yak remove`](CLI.md#yak-remove) edit its
dependencies.

```yaml
package:
  name: web                    # required; an identifier
  version: 1.4.0               # optional
  description: The web tier    # optional
  context: context.yak         # optional; the package context
dependencies:
  - name: shared               # a package: shared.x.y is ../shared/x/y.yak
    source: ../shared
  - name: base                 # a module: base is third_party/base.yak
    source: third_party/base.yak
  - name: acme
    source: git+https://github.com/acme/lib.git
    version: ^1.2.0
```

## Package

| Key | Meaning |
| --- | --- |
| `name` | The package's name, an identifier. Required. |
| `version` | The package's version. |
| `description` | What the package is for. |
| `context` | The package's [context file](#the-package-context). |

## Dependencies

`dependencies` is a list, and each entry is a mapping of these keys:

| Key | Meaning |
| --- | --- |
| `name` | The import path the dependency goes under. Required. |
| `source` | Its location: a local path, relative to `yak.pkg`, or a [remote package](SPEC.md#remote-packages). Required. |
| `version` | The versions of a remote package the package accepts. Required for a remote package; a local path has none. |

A `name` is a dotted path, which no two dependencies share and which cannot
begin with `std`. [Resolution](SPEC.md#resolution) describes which imports it
covers. A local source ending in `.yak` or `.yakl` is a module; any other
must be a package, a directory with a `yak.pkg` of its own. A remote
source names no branch, tag or commit: its `version` is a constraint, as
`semver.satisfies` takes, and picks the tag.

## The package context

`package.context` names the package's context file, a template relative to
`yak.pkg` and beneath it. A template the package holds is not rendered
against the [context](SPEC.md#context) the rendering is given, but against what the
context file renders when it is evaluated against that context. The context
file can fill in defaults, pick them by what the context says, compute values
every template shares, and check the context with a
[`schema $$`](SPEC.md#the-document-and-the-context):

```yaml
import { std.files, std.yaml }

schema* $$ =
  env: "dev" | "prod" = "dev"

let load = (f) => yaml.decode(files.read(f))

<<: load("defaults.yaml")
<<: if $$.env == "prod" then load("prod.yaml") else {}
<<: $$
fullname: "\($$.env)-\(.name)"
```

What the context file renders is read back as a context file is, so a
template sees plain data: hidden and `:?` entries are left out, and a function
is an error. It must be a mapping, and several documents merge in order. The
context file is evaluated as any template is, so `$filepath` names it and
`$yak.format` is `yaml`, the format it is read back from. Rendering the context
file itself renders it against the context it is given.

A dependency's context file applies to its modules too. An import that enters
the package from another evaluates the context file against the importer's
context, so each importer can hand the dependency its own values, and the
dependency fills in what it needs around them. A module that two importers
hand different contexts is evaluated once for each; a package without a
context file hands its modules the importer's context as it is.
[Packages](SPEC.md#packages) describes how a cycle of imports reads it, and
[CLI.md](CLI.md#package-context) how a rendering hands it the context and how
to skip it.

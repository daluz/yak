# YakPkg files

<p align="center">
  <img src="assets/mascot.png" alt="yak's mascot, a shaggy brown yak" width="240">
</p>

A [package](SPEC.md#packages) is a directory with a `yak.pkg` file at its
root, which names the package and lists what it depends on. It holds one
plain YAML document, not yak. Unknown and repeated keys are errors.
[`yak package init`](CLI.md#yak-package-init) writes one, and
[`yak add`](CLI.md#yak-add) and [`yak remove`](CLI.md#yak-remove) edit its
dependencies.

```yaml
package:
  name: web                    # required; an identifier
  version: 1.4.0               # optional
  description: The web tier    # optional

hooks:
  context: _context.yak        # optional; the package context
  outputs: _outputs.yak        # optional; what the package renders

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
| `context` | The older spelling of `hooks.context`. Do not give both. |

## Hooks

A hook names one `.yak` template relative to `yak.pkg` and beneath it.
By convention, use `_context.yak` and `_outputs.yak` at the package root.
Neither the location nor the `_` prefix is required. Only the declarations
make them hooks: an undeclared `_example.yak` is an ordinary template.

The [context hook](#the-package-context) computes the context, then the
[outputs hook](#the-outputs-plan) reads it to select what to render.
Neither hook is itself an output. Both are optional, and they must name
different files. Importing a module never runs the outputs hook.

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

`hooks.context` names the package's context file. It reads the supplied
[context](SPEC.md#context) and renders the mapping the package's templates
read as `$$` by default. It can fill in defaults, pick them by what the context says, compute values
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

## The outputs plan

Without `hooks.outputs`, [directory rendering](CLI.md#rendering-a-directory)
discovers templates as usual and renders no dependencies by name. With it,
the hook gives the whole plan. It renders one YAML document holding a
sequence. An empty sequence writes nothing. A `null` item is ignored, so
`if` without `else` can leave an entry out:

```yaml
- template: "service.yak"
- if $$.ingress.enabled then {template: "ingress.yak"}
- if $$.rbac then {glob: "rbac/**/*.yak"}
- if $$.shared.enabled then {dependency: "shared", context: $$.shared}
```

Each non-null entry is a mapping with exactly one selector:

- `template` names a renderable template relative to the package root.
- `glob` selects templates relative to the same root, using the patterns
  of [`files.glob`](STDLIB.md#stdfiles). Matching nothing is an error.
  Neither selector sees libraries, hidden paths, hooks, the package's
  `vendor/` or templates in another package.
- `dependency` names a declared dependency, not a source or a path.
  It must be a package, not a single module. It renders beneath a directory
  named for the dependency, with its own context and outputs hooks.
  A cycle of rendered packages is an error.

Two optional keys apply to all three:

- `context` is a mapping **in place of** the package's effective context.
  Omit it to pass that context on unchanged. A local template reads the
  mapping directly; a dependency applies its own context hook to it.
- `output` names a file for `template` and a directory for `glob` or
  `dependency`, relative to the package's output directory and beneath it.
  A glob preserves each match's package-relative path under that directory.
  An explicit filename selects the format as `-o` does.

For example, to render `shared` once per enabled tenant:

```yaml
[
  {dependency: "shared", context: tenant, output: "tenants/\(tenant.name)"}
  for tenant in $$.tenants if tenant.enabled
]
```

Entries can reuse a source, but two outputs cannot write the same file.
An output cannot overwrite a discovered template or a declared hook.
The plan affects neither what `yak sync` vendors nor what a template can
import. Rendering a single template does not consult the plan.

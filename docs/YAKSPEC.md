# YakSpec files

<p align="center">
  <img src="assets/mascot.png" alt="yak's mascot, a shaggy brown yak" width="240">
</p>

A yakspec file, named `NAME.yakspec`, says in one place what a release renders:

* the packages
* the context each package is rendered against
* the options that [`yak render`](CLI.md#yak-render)'s flags would otherwise give
* the directory every output goes beneath.

It is written in yak, but it is no module of the language:
nothing imports it, and it belongs to no package, so one inside a package's
directory is an error. [`yak spec`](CLI.md#yak-spec) writes and renders one.

```yaml
import std.env

spec: "yakspec/v1"

context:
  env: env.get("DEPLOY_ENV", "dev")
  region: "eu-west-1"
  replicas: 2

packages:
  - source: "web"
    context:
      replicas: 4
  - source: "db"
```

```console
$ DEPLOY_ENV=prod yak spec render release.yakspec
```

## Evaluation

The yakspec file is evaluated outside strict mode against an empty context.
It can read `std.env` and `std.files` and [import modules by their file
paths](SPEC.md#modules). Imports follow the usual [package context
rules](SPEC.md#packages). `skipPackageContext` applies only to the packages
the spec selects for rendering.

What the file renders is read back as plain data, as a package context
file's is. It holds one document, which cannot declare `schema $$`, since
there is no context to check. The packages it names render in strict mode
unless it says otherwise.

## Keys

| Key | Meaning | Default |
| --- | --- | --- |
| `spec` | The yakspec version, `"yakspec/v1"`. | `"yakspec/v1"` |
| `packages` | The packages to render, in order. Required. | |
| `output` | The directory every output goes beneath, relative to the yakspec file. | `"build"` |
| `context` | The context every package is rendered against. | `{}` |
| `format` | As `--format`. | as for a directory |
| `strict` | `false` renders the packages as `--strict=false` does. | `true` |
| `keepNullDocuments` | As `--keep-null-documents`. | `false` |
| `skipSchemaChecks` | As `--skip-schema-checks`. | `false` |
| `skipPackageContext` | As `--skip-package-context`. | `false` |
| `plainHttp` | As `--plain-http`. | `false` |

## Packages

Each entry of `packages` is a mapping. Its `source` is a package's directory,
relative to the yakspec file, or a [git or OCI reference](SPEC.md#remote-packages),
which is fetched as `yak render` fetches one; either way it must hold a
`yak.pkg` at its root. It may carry a `context` of its own, which merges
over the top-level one as a later `-c` file merges over an earlier one, and
the result is what the package's [context file](CLI.md#package-context) reads.
With the yakspec above, `web` reads `replicas: 4` and `db` reads `replicas: 2`.

## Output

Each package's templates go beneath a directory of `output` named for the
package, as its `yak.pkg` names it, laid out as
[rendering a directory](CLI.md#rendering-a-directory) lays them out under
`--output-dir`. A package's [outputs plan](YAKPKG.md#the-outputs-plan)
selects templates and dependencies beneath that same directory. It reads
the merged context after the package's context hook, or the merged context
itself with `skipPackageContext`. The yakspec above writes:

```text
build/web/service.yaml
build/web/deploy/app.yaml
build/web/deploy/app.toml
build/db/db.yaml
```

Two templates that would write the same file are an error, whether they
belong to one package or to two packages of the same name. Nothing is
written unless every template renders.

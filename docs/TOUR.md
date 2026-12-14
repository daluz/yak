# A tour of yak

<p align="center">
  <img src="assets/mascot.png" alt="yak's mascot, a shaggy brown yak" width="240">
</p>

This tour introduces yak one feature at a time, from a file that looks like
ordinary YAML to a pair of Kubernetes manifests built from layered
configuration. Blocks are labeled as templates, context files, libraries,
package files, expected output, or intentional errors. Each example is
independent: save its input files in a separate directory, keeping any
subdirectories shown in their names. Context files are passed
with `-c`; expected output is shown for comparison and is not an input file.
For the precise rules, [SPEC.md](SPEC.md) defines the language and
[CLI.md](CLI.md) documents the command line tool.

- [1. Your first template](#1-your-first-template)
- [2. Values](#2-values)
- [3. Strings](#3-strings)
- [4. Mappings, sequences and keys](#4-mappings-sequences-and-keys)
- [5. References](#5-references)
- [6. The context](#6-the-context)
- [7. Hidden and optional entries](#7-hidden-and-optional-entries)
- [8. Let bindings](#8-let-bindings)
- [9. Comments](#9-comments)
- [10. Several documents](#10-several-documents)
- [11. Operators](#11-operators)
- [12. Merging](#12-merging)
- [13. Conditionals](#13-conditionals)
- [14. Functions](#14-functions)
- [15. Comprehensions](#15-comprehensions)
- [16. Built-in functions](#16-built-in-functions)
- [17. Destructuring](#17-destructuring)
- [18. Modules and the standard library](#18-modules-and-the-standard-library)
- [19. Schemas](#19-schemas)
- [20. Packages](#20-packages)
- [21. Output formats](#21-output-formats)
- [22. Putting it together](#22-putting-it-together)
- Appendix:
    - [A1. Yakspec files](#a1-yakspec-files)

## 1. Your first template

Install the tool:

```console
$ go install github.com/daluz/yak/cmd/yak@latest
```

A yak template is a `.yak` file. Save this as `hello.yak`:

**Template: `hello.yak`** <!-- example: hello template hello.yak -->

```yaml
name: "web"
replicas: 2
greeting: "hello from \(.name)"
```

and render it:

```console
$ yak render hello.yak
name: web
replicas: 2
greeting: hello from web
```

Most of that is plain YAML. The new part is `\(.name)`, which writes the
`name` entry beside it into the string. The rest of the tour is about what can
go between those parentheses, and anywhere else a value can be written.

## 2. Values

yak has the values YAML has: strings, integers, floats, booleans, `null`,
mappings and sequences.

**Template: `values.yak`** <!-- example: values template values.yak -->

```yaml
name: "web"
port: 8080
ratio: 0.75
enabled: true
owner: null
```

The first rule to learn: **strings are always quoted**. An unquoted value is
an expression, so forgetting the quotes is an error:

**Intentional error: `values.yak`** <!-- example: unquoted error values.yak -->

```yaml
name: web
```

```console
$ yak render values.yak
```

<!-- example: unquoted diagnostic values.yak -->

```console
yak: values.yak:1:7: unknown identifier "web"; strings must be quoted, and no "let" binding is in scope here
```

Only `true` and `false` are booleans. The other words YAML accepts are errors
that say what to write instead:

**Intentional error: `values.yak`** <!-- example: boolean error values.yak -->

```yaml
enabled: yes
```

<!-- example: boolean diagnostic values.yak -->

```console
yak: values.yak:1:10: "yes" is not a boolean in yak; write true, or quote it to make it a string
```

YAML's anchors (`&name`), aliases (`*name`) and tags (`!!str`) are gone too.
The features in the rest of this tour replace them, and a tag returns in
[section 19](#19-schemas) to check a value against a schema.

## 3. Strings

Double and single quotes mean the same thing, as in Python. Both process
backslash escapes, so pick whichever quote the text does not contain:

**Template: `app.yak`** <!-- example: quotes template app.yak -->

```yaml
double: "a tab:\there"
single: 'caf\u00e9'
apostrophe: "it's"
quoted: 'say "hi"'
```

renders as:

**Expected output** <!-- example: quotes output app.yak -->

```yaml
double: "a tab:\there"
single: café
apostrophe: it's
quoted: say "hi"
```

### Interpolation

Every string, in either quote, can hold an expression in `\( ... )`. Any
expression works there, not only a reference:

**Template: `app.yak`** <!-- example: interpolation template app.yak -->

```yaml
service: "web"
port: 8080
url: "http://\(.service):\(.port)/"
next: "port \(.port + 1) is free"
helm: "{{ .Values.name }}"
literal: "\\(not interpolated)"
```

renders as:

**Expected output** <!-- example: interpolation output app.yak -->

```yaml
service: web
port: 8080
url: http://web:8080/
next: port 8081 is free
helm: '{{ .Values.name }}'
literal: \(not interpolated)
```

Braces and `$` are plain text, so Go templates, Prometheus queries and shell
variables pass through untouched. Writing `\\(` gives a literal `\(`.

### Raw strings

An `r` prefix turns off both interpolation and escapes, which suits text full
of backslashes, such as a regular expression:

**Template: `app.yak`** <!-- example: raw template app.yak -->

```yaml
pattern: r"^\(\d+\)$"
```

renders as:

**Expected output** <!-- example: raw output app.yak -->

```yaml
pattern: ^\(\d+\)$
```

The one escape a raw string still reads is its own quote, so `r"say \"\d\""`
is `say "\d"`.

### Block scalars

YAML's literal block scalar, `|`, keeps its line breaks as usual. It
interpolates like any other string, and `r|` makes a raw one:

**Template: `app.yak`** <!-- example: block-scalars template app.yak -->

```yaml
service: "web"
notes: |
  \(.service) keeps its line breaks.
  This is the second line.
script: r|
  echo "${HOME} and \(this) stay as written"
```

renders as:

**Expected output** <!-- example: block-scalars output app.yak -->

```yaml
service: web
notes: |
  web keeps its line breaks.
  This is the second line.
script: |
  echo "${HOME} and \(this) stay as written"
```

The folded block scalar, `>`, is gone, since `>` compares numbers in yak.
`strings.fold`, from [the standard library](#the-standard-library), folds the
lines of a `|` block instead.

## 4. Mappings, sequences and keys

Mappings and sequences are written as in YAML, in block style or in flow
style:

**Template: `app.yak`** <!-- example: collections template app.yak -->

```yaml
service:
  name: "web"
  ports:
    - 80
    - 443
  labels: {app: "web", tier: "frontend"}
  zones: ["a", "b"]
```

A key is a bare name, a quoted string, which interpolates like any other, or
an expression in parentheses that gives a string:

**Template: `app.yak`** <!-- example: keys template app.yak -->

```yaml
plain-key: 1
"a key with spaces": 2
"port-\(80 + 1)": 3
("api" + "-v2"): 4
for: 5
```

renders as:

**Expected output** <!-- example: keys output app.yak -->

```yaml
plain-key: 1
a key with spaces: 2
port-81: 3
api-v2: 4
for: 5
```

Words such as `for` and `if` mean something in expressions, but still work as
keys. Writing the same key twice in one mapping is an error.

## 5. References

You have already seen `.name`, which reads a field of the mapping it is
written in. Each extra dot walks one mapping outward, and `$` starts from the
root of the document:

**Template: `app.yak`** <!-- example: references template app.yak -->

```yaml
name: "shop"
metadata:
  app: ..name
  label: "\(.app)-web"
  annotations:
    root: $.name
    grandparent: ...name
```

renders as:

**Expected output** <!-- example: references output app.yak -->

```yaml
name: shop
metadata:
  app: shop
  label: shop-web
  annotations:
    root: shop
    grandparent: shop
```

`.app` is a sibling of `label`, `..name` is a field of the parent mapping,
and `...name` of the grandparent. Sequences do not count as a level, so `..`
inside a sequence item still reaches the mapping that holds the sequence.
Fields and indices chain, and a negative index counts from the end:

**Template: `app.yak`** <!-- example: indices template app.yak -->

```yaml
name: "shop"
ports:
  - name: "http"
    owner: ..name
  - name: "https"
    owner: ..name
first: $.ports[0].name
last: $.ports[-1].name
```

renders as:

**Expected output** <!-- example: indices output app.yak -->

```yaml
name: shop
ports:
  - name: http
    owner: shop
  - name: https
    owner: shop
first: http
last: https
```

Values are evaluated lazily, so a reference may point at something written
further down:

**Template: `app.yak`** <!-- example: forward-reference template app.yak -->

```yaml
alias: .name
name: "web"
```

A value that ends up depending on itself is reported as a circular reference,
along with the positions that form the cycle.

`$` can also be spelled `$root`.

## 6. The context

Data from outside the template, such as an environment name or a list of
ports, is the *context*. It is given with `-c` as YAML or JSON files, and read
with `$$` (or `$context`, or `$ctx`, in full).

Save this as `prod.yaml`:

**Context file: `prod.yaml`** <!-- example: context context prod.yaml -->

```yaml
app: shop
env: prod
replicas: 3
```

and this as `app.yak`:

**Template: `app.yak`** <!-- example: context template app.yak -->

```yaml
name: "\($$.app)-web"
environment: $context.env
replicas: $$.replicas
```

```console
$ yak render app.yak -c prod.yaml
name: shop-web
environment: prod
replicas: 3
```

Several `-c` files merge into one context, later files winning, which layers
an environment's overrides on a base configuration. The context is plain
YAML, not yak: it needs no quotes, and nothing in it is interpolated.
YAML anchors and `<<` merge keys work in context files. A merge is shallow:
explicit fields always win, and earlier mappings in a merge list win over
later ones. Cyclic aliases are an error.

### Values that may be missing

Reading a field the context does not have is an error:

**Intentional error: `app.yak`** <!-- example: missing error app.yak -->

```yaml
region: $$.region
```

<!-- example: missing diagnostic app.yak -->

```console
yak: app.yak:1:9: no field "region" in mapping (the mapping is empty)
```

`?.` reads a field that may not be there, giving `null` instead of failing,
and `??` replaces a `null`. They are usually written together:

**Template: `app.yak`** <!-- example: defaults template app.yak -->

```yaml
replicas: $$?.replicas ?? 1
region: $$?.region ?? "us-east-1"
tls: $$?.tls?.enabled ?? false
```

Rendered without a context, that gives:

**Expected output** <!-- example: defaults output app.yak -->

```yaml
replicas: 1
region: us-east-1
tls: false
```

Each `?` covers one step, so a chain that may break anywhere, like
`$$?.tls?.enabled`, needs one at every step. `?[` does the same for an index.
Only `null` triggers `??`; `false`, `0` and `""` are values like any other.

## 7. Hidden and optional entries

`::` instead of `:` keeps an entry out of the output but available to
references, so shared defaults can sit beside the data that uses them:

**Template: `app.yak`** <!-- example: hidden template app.yak -->

```yaml
defaults::
  image: "alpine"
  tag: "3.20"
services:
  web:
    image: "\($.defaults.image):\($.defaults.tag)"
```

renders as:

**Expected output** <!-- example: hidden output app.yak -->

```yaml
services:
  web:
    image: alpine:3.20
```

`:?` leaves an entry out only when its value is `null`, so an entry the
context may not supply disappears instead of rendering as `null`:

**Template: `app.yak`** <!-- example: optional template app.yak -->

```yaml
replicas:? $$?.replicas
selector:? $$?.selector
debug:? false
```

Rendered without a context, only `debug` remains, because `false` is not
`null`:

**Expected output** <!-- example: optional output app.yak -->

```yaml
debug: false
```

## 8. Let bindings

A hidden entry still belongs to a mapping. When a value just needs a name,
`let` gives it one. Bindings render nothing; write the name to read one
back:

**Template: `app.yak`** <!-- example: let template app.yak -->

```yaml
let name = "web"
let port = 8080

service: name
url: "http://\(name):\(port)"
```

renders as:

**Expected output** <!-- example: let output app.yak -->

```yaml
service: web
url: http://web:8080
```

Several bindings can share a `let { ... }` block, one per line or separated
by commas, and a binding's value may be an indented block like any mapping
value:

**Template: `app.yak`** <!-- example: let-block template app.yak -->

```yaml
let {
  region = "us-east-1"
  zone = "\(region)a"
}
let { retries = 3, timeout = 30 }

let defaults =
  image: "alpine"
  tag: "3.20"

placement: zone
client: {retries: retries, timeout: timeout}
image: "\(defaults.image):\(defaults.tag)"
```

renders as:

**Expected output** <!-- example: let-block output app.yak -->

```yaml
placement: us-east-1a
client:
  retries: 3
  timeout: 30
image: alpine:3.20
```

### Scope

A binding is visible in the block it is written in and everything nested
inside it. One in an inner block shadows an outer one of the same name, and
one written among the entries of a mapping can read that mapping's fields:

**Template: `app.yak`** <!-- example: scope template app.yak -->

```yaml
let tier = "shared"
web:
  let tier = "frontend"
  tier: tier
api:
  tier: tier
service:
  name: "shop"
  let label = "\(.name)-web"
  labels:
    app: label
```

renders as:

**Expected output** <!-- example: scope output app.yak -->

```yaml
web:
  tier: frontend
api:
  tier: shared
service:
  name: shop
  labels:
    app: shop-web
```

Like everything else, bindings are lazy: one may be used above the line that
declares it, and one that is never used is never evaluated.

Binding a name again in the same block rebinds it from that line down, and
the new value can build on the old one:

**Template: `app.yak`** <!-- example: rebinding template app.yak -->

```yaml
let tag = "v1"
staging:
  image: "app:\(tag)"
let tag = "\(tag)-patched"
production:
  image: "app:\(tag)"
```

renders as:

**Expected output** <!-- example: rebinding output app.yak -->

```yaml
staging:
  image: app:v1
production:
  image: app:v1-patched
```

## 9. Comments

Comments are part of the output. One above an entry stays above it, and one
beside a value stays beside it, even after a comma in a flow collection.
A comment that starts with `## ` is a note
for whoever edits the template, and is left out:

**Template: `app.yak`** <!-- example: comments template app.yak -->

```yaml
# The public face of the service.
service:
  name: "web"    # and its DNS label
  ## A note for whoever edits this template next.
  port: 8080

let {
  # Where everything lands.
  region = "us-east-1"
}

placement: region
```

renders as:

**Expected output** <!-- example: comments output app.yak -->

```yaml
# The public face of the service.
service:
  name: web # and its DNS label
  port: 8080
# Where everything lands.
placement: us-east-1
```

A binding renders nothing, so its comments travel to wherever it is read
back, which is why the comment on `region` came out above `placement`.

## 10. Several documents

A file can hold several documents separated by `---`, as in YAML. Each one has
its own bindings and its own `$`; the context is shared by all of them. Given
a context of `{app: shop}`:

**Context file: `context.yaml`** <!-- example: documents context context.yaml -->

```yaml
app: shop
```

**Template: `app.yak`** <!-- example: documents template app.yak -->

```yaml
let name = "web"

kind: "Deployment"
metadata:
  name: name
---
kind: "Service"
metadata:
  name: "\($$.app)-svc"
spec:
  selector: $.metadata
```

renders as:

**Expected output** <!-- example: documents output app.yak -->

```yaml
kind: Deployment
metadata:
  name: web
---
kind: Service
metadata:
  name: shop-svc
spec:
  selector:
    name: shop-svc
```

A document holding nothing but bindings renders nothing at all. A section can
also write one document per item of a list, which
[section 15](#a-document-per-item) shows.

## 11. Operators

Arithmetic works on numbers, and `+` also joins two strings or two sequences:

**Template: `app.yak`** <!-- example: arithmetic template app.yak -->

```yaml
replicas: 3
memory: .replicas * 512
half: .replicas / 2
remainder: 7 % 2
spare: 10 - .replicas
negated: -.replicas
name: "shop" + "-web"
ports: [80] + [443]
```

renders as:

**Expected output** <!-- example: arithmetic output app.yak -->

```yaml
replicas: 3
memory: 1536
half: 1.5
remainder: 1
spare: 7
negated: -3
name: shop-web
ports:
  - 80
  - 443
```

Two integers give an integer, except that `/` always gives a float, so
`3 / 2` is `1.5` rather than a silently truncated `1`.

`-` can appear inside a name like `plain-key`, so a subtraction needs spaces
on both sides. `a-b` is one name, `a - b` is a subtraction, and `a -b` is an
error that says so:

```console
yak: app.yak:2:11: a subtraction needs whitespace on both sides of its "-"
```

Comparisons answer booleans. Comparing an integer with a float keeps the
integer exact: `9007199254740993 > 9007199254740992.0` is `true`.
Sequences are ordered item by item, by the first
items that differ. `in` asks whether a sequence holds an item, a mapping holds
a key, or a string holds a substring. `and`, `or` and `not` are spelled as
words. Given a context of
`{env: prod, roles: [web, worker], url: https://shop.example.com}`:

**Context file: `context.yaml`** <!-- example: comparisons context context.yaml -->

```yaml
env: prod
roles: [web, worker]
url: https://shop.example.com
```

**Template: `app.yak`** <!-- example: comparisons template app.yak -->

```yaml
prod: $$.env == "prod"
big: 2 < 10
older: [1, 9, 4] < [1, 10, 0]
web: "web" in $$.roles
secure: "https://" in $$.url
legacy: $$.env not in ["dev", "staging"]
alerting: $$.env == "prod" and not ("batch" in $$.roles)
```

renders every entry as `true`.

## 12. Merging

`<<` merges two mappings, and the one on the right wins. The merge goes as
deep as both sides hold mappings, so overriding one field of a nested mapping
keeps its siblings:

**Template: `app.yak`** <!-- example: merge template app.yak -->

```yaml
let defaults = {image: "nginx", limits: {cpu: 1, memory: 256}}

container: defaults << {limits: {memory: 512}, port: 8080}
untouched: defaults.limits
```

renders as:

**Expected output** <!-- example: merge output app.yak -->

```yaml
container:
  image: nginx
  limits:
    cpu: 1
    memory: 512
  port: 8080
untouched:
  cpu: 1
  memory: 256
```

Merging builds a new mapping and leaves both sides as they were. Anything that
is not a mapping on both sides is replaced outright, so `<<` never appends to
a sequence; that is what `+` is for. The built-in `merge` names the other
choices: `deep = false` makes the merge shallow, and `append = true` joins the
sequences both sides hold:

**Template: `app.yak`** <!-- example: merge-options template app.yak -->

```yaml
let base = {args: ["-v"], limits: {cpu: 1, memory: 256}}

shallow: merge(base, {limits: {memory: 512}}, deep = false)
appended: merge(base, {args: ["-q"]}, append = true)
```

renders as:

**Expected output** <!-- example: merge-options output app.yak -->

```yaml
shallow:
  args:
    - -v
  limits:
    memory: 512
appended:
  args:
    - -v
    - -q
  limits:
    cpu: 1
    memory: 256
```

### The merge key

Written where a key belongs, `<<` merges into the mapping it is written in,
like YAML's merge key without the anchor. The merge overrides the entries
above it, and the entries below it override the merge. Several merges apply
from top to bottom, even for nested keys:

**Template: `app.yak`** <!-- example: merge-key template app.yak -->

```yaml
let defaults = {image: "nginx", limits: {cpu: 1, memory: 256}}

container:
  image: "alpine"
  <<: defaults
  tag: "1.27"
  limits:
    memory: 512
```

renders as:

**Expected output** <!-- example: merge-key output app.yak -->

```yaml
container:
  image: nginx
  tag: "1.27"
  limits:
    cpu: 1
    memory: 512
```

The entry modifiers work on a merge too. `<<::` brings entries in hidden, for
references to read, and `<<:?` merges nothing when the value is `null`, which
suits optional overrides from the context:

**Template: `app.yak`** <!-- example: hidden-merge template app.yak -->

```yaml
let defaults = {image: "nginx", limits: {cpu: 1, memory: 256}}

sidecar:
  <<:: defaults
  <<:? $$?.overrides
  cpu: .limits.cpu
```

renders as:

**Expected output** <!-- example: hidden-merge output app.yak -->

```yaml
sidecar:
  cpu: 1
```

## 13. Conditionals

`if ... then ... else ...` chooses between two values. Only the branch that is
chosen is evaluated, and an `else` may hold another `if` to form a chain:

**Context file: `context.yaml`** <!-- example: conditional context context.yaml -->

```yaml
env: staging
```

**Template: `app.yak`** <!-- example: conditional template app.yak -->

```yaml
env: $$.env
replicas: if .env == "prod" then 5 else 1
tier: if .replicas > 3 then "gold" else if .replicas > 1 then "silver" else "bronze"
debug:? if .env != "prod" then true
banner:
  if .env == "prod"
  then "serving live traffic"
  else "not for production use"
```

With a context of `{env: staging}` that renders as:

**Expected output** <!-- example: conditional output app.yak -->

```yaml
env: staging
replicas: 1
tier: bronze
debug: true
banner: not for production use
```

Without `else`, a false condition gives `null`, so with `:?` an entry appears
only under some condition: with `env: prod`, `debug` would be left out. A long
conditional can span several lines, as `banner` does.

The condition must be a boolean. yak has no "truthy" values, so `if 1` is an
error:

```console
yak: app.yak:1:7: the condition of an "if" must be a boolean, found integer
```

## 14. Functions

A binding whose name is followed by parameters is a function. A parameter
can have a default, and arguments are given by position, by name, or by
position and then by name:

**Template: `app.yak`** <!-- example: functions template app.yak -->

```yaml
let url(host, port = 8080, scheme = "https") = "\(scheme)://\(host):\(port)"

default: url("web.example.com")
positional: url("web.example.com", 443)
named: url(port = 443, host = "api.example.com")
mixed: url("api.example.com", scheme = "http")
```

renders as:

**Expected output** <!-- example: functions output app.yak -->

```yaml
default: https://web.example.com:8080
positional: https://web.example.com:443
named: https://api.example.com:443
mixed: http://api.example.com:8080
```

The body of a function can be an indented block, so a function can build a
whole mapping:

**Template: `app.yak`** <!-- example: block-function template app.yak -->

```yaml
let endpoint(name) =
  host: "\(name).example.com"
  port: 443

web: endpoint("web")
api: endpoint("api")
```

renders as:

**Expected output** <!-- example: block-function output app.yak -->

```yaml
web:
  host: web.example.com
  port: 443
api:
  host: api.example.com
  port: 443
```

A function body is evaluated where the function was written, not where it is
called. Here `.name` always means the `name` beside the declaration:

**Template: `app.yak`** <!-- example: function-scope template app.yak -->

```yaml
name: "shop"
let label(suffix) = "\(.name)-\(suffix)"
labels:
  app: label("web")
  tier: label("api")
```

renders as:

**Expected output** <!-- example: function-scope output app.yak -->

```yaml
name: shop
labels:
  app: shop-web
  tier: shop-api
```

### Functions as values

A function is a value: it can be passed to another function, returned from
one, or bound to a second name. An inline function has no name, so its
parameters go in parentheses and `=>` separates them from the body:

**Template: `app.yak`** <!-- example: function-values template app.yak -->

```yaml
let apply(fn, to) = fn(to)
let twice(s) = "\(s)\(s)"

named: apply(twice, "ab")
anonymous: apply((s) => "<\(s)>", "tag")

let adder = (n) => (x) => x + n
curried: adder(5)(3)
```

renders as:

**Expected output** <!-- example: function-values output app.yak -->

```yaml
named: abab
anonymous: <tag>
curried: 8
```

Anonymous functions are what you will pass most often, to the built-in
functions in section 16.

## 15. Comprehensions

A comprehension builds a sequence or a mapping by walking a sequence. Write
one element followed by `for name in source`, and the element is evaluated
once per item. An `if` clause keeps only the items it accepts. Given this
context:

**Context file: `context.yaml`** <!-- example: comprehension context context.yaml -->

```yaml
host: shop.example.com
ports:
  - name: http
    number: 80
  - name: metrics
    number: 9090
```

the template

**Template: `app.yak`** <!-- example: comprehension template app.yak -->

```yaml
names: ["port-\(p.name)" for p in $$.ports]
by-name: {(p.name): p.number for p in $$.ports}
privileged: [p.name for p in $$.ports if p.number < 1024]
urls: {"\(p.name)": "http://\($$.host):\(p.number)" for p in $$.ports}
```

renders as:

**Expected output** <!-- example: comprehension output app.yak -->

```yaml
names:
  - port-http
  - port-metrics
by-name:
  http: 80
  metrics: 9090
privileged:
  - http
urls:
  http: http://shop.example.com:80
  metrics: http://shop.example.com:9090
```

A mapping comprehension takes any kind of key, and two items that produce the
same key are an error. Comprehensions nest, and the loop variable is visible
to everything inside the element:

**Template: `app.yak`** <!-- example: nested-comprehension template app.yak -->

```yaml
matrix: [["\(a)-\(b)" for b in ["east", "west"]] for a in ["eu", "us"]]
```

renders as:

**Expected output** <!-- example: nested-comprehension output app.yak -->

```yaml
matrix:
  - - eu-east
    - eu-west
  - - us-east
    - us-west
```

Several `for` clauses in one comprehension walk every combination instead,
giving one flat sequence. Each clause may have its own `if`, and a later one
sees the names of those before it:

**Template: `app.yak`** <!-- example: multiple-loops template app.yak -->

```yaml
zones: ["\(a)-\(b)" for a in ["eu", "us"] for b in ["east", "west"] if a != "us" or b == "east"]
```

renders as:

**Expected output** <!-- example: multiple-loops output app.yak -->

```yaml
zones:
  - eu-east
  - eu-west
  - us-east
```

### A document per item

A section written with `---:` writes one document per item of a sequence,
which is how a file renders as many manifests as a list has items. Given a
context of `{namespace: argocd, projects: [platform, payments]}`:

**Context file: `context.yaml`** <!-- example: document-comprehension context context.yaml -->

```yaml
namespace: argocd
projects: [platform, payments]
```

**Template: `app.yak`** <!-- example: document-comprehension template app.yak -->

```yaml
let project(name) =
  kind: "AppProject"
  metadata:
    name: name
    namespace: $$.namespace

---: [project(p) for p in $$.projects]
```

renders as:

**Expected output** <!-- example: document-comprehension output app.yak -->

```yaml
kind: AppProject
metadata:
  name: platform
  namespace: argocd
---
kind: AppProject
metadata:
  name: payments
  namespace: argocd
```

`---:` stands at the start of a line and alone in its section, beside nothing
but bindings, imports and schemas; other documents go in sections of their
own. Its value must be a sequence, and a `null` item renders nothing, so
`---: [if $$.debug then {debug: true}]` writes a document only when asked to.
A section like this writes several documents, so it has no `$`.

## 16. Built-in functions

A handful of functions need no import. `size` measures a sequence, a mapping
or a string, `empty` asks whether a value is `null` or has nothing in it, and
`nempty` turns an empty value into `null`, which pairs with `:?`; `nullif`
does the same for any value its predicate answers `true` for. `prune`
removes the empty values from inside a collection, however deep. Given a
context of
`{labels: {}, annotations: {team: platform}}`:

**Context file: `context.yaml`** <!-- example: builtins context context.yaml -->

```yaml
labels: {}
annotations: {team: platform}
```

**Template: `app.yak`** <!-- example: builtins template app.yak -->

```yaml
ports: [80, 443]
count: size(.ports)
letters: size("café")
nothing: empty("")
labels:? nempty($$?.labels)
annotations:? nempty($$?.annotations)
replicas:? nullif(0, (n) => n == 0)
metadata: prune({labels: $$.labels, owner: "", team: [$$.annotations.team, null]})
```

renders as:

**Expected output** <!-- example: builtins output app.yak -->

```yaml
ports:
  - 80
  - 443
count: 2
letters: 4
nothing: true
annotations:
  team: platform
metadata:
  team:
    - platform
```

`size` counts characters rather than bytes, and the empty `labels` from the
context was dropped instead of rendering as `{}`, both at the top and inside
`metadata`. `replicas` was dropped too, since its predicate answered `true`
for `0`.

`render` turns a value into the text an output format would write for it,
YAML unless another is named. A ConfigMap, which holds whole files as
strings, wants exactly that:

**Template: `app.yak`** <!-- example: render template app.yak -->

```yaml
let config = {name: "web", ports: [80, 443]}

kind: "ConfigMap"
data:
  "app.yaml": render(config)
  "app.json": render(config, "json")
```

renders as:

**Expected output** <!-- example: render output app.yak -->

```yaml
kind: ConfigMap
data:
  app.yaml: |
    name: web
    ports:
      - 80
      - 443
  app.json: |
    {
      "name": "web",
      "ports": [
        80,
        443
      ]
    }
```

### Conversions

`int`, `float`, `bool` and `str` move a value between the scalar types, which
a context written from environment variables, where everything is a string,
often needs. They also go by the full names of their types, `integer`,
`boolean` and `string`. `type` names the type of a value. Given a context of
`{replicas: "3", debug: "false", port: 8080}`:

**Context file: `context.yaml`** <!-- example: conversions context context.yaml -->

```yaml
replicas: "3"
debug: "false"
port: 8080
```

**Template: `app.yak`** <!-- example: conversions template app.yak -->

```yaml
replicas: int($$.replicas)
debug: bool($$.debug)
port: str($$.port)
ratio: float(1)
kind: type($$.replicas)
```

renders as:

**Expected output** <!-- example: conversions output app.yak -->

```yaml
replicas: 3
debug: false
port: "8080"
ratio: 1.0
kind: string
```

The conversions are strict: `int(3.9)`, `int("3.5")` and `bool("yes")` are
errors rather than guesses, and rounding a float is left to `std.math`.

### Sequences

`sort`, `reverse`, `unique`, `flatten`, `slice`, `range`, `sum`, `min`,
`max`, `some` and `every` work on sequences. The ones that compare or test
items accept a function, usually an anonymous one:

**Template: `app.yak`** <!-- example: sequences template app.yak -->

```yaml
let services = [
  {name: "web", weight: 3, ports: [443, 80]},
  {name: "api", weight: 1, ports: [8080]},
  {name: "jobs", weight: 2, ports: [80]},
]

ports: sort(unique(flatten([s.ports for s in services])))
by-weight: [s.name for s in sort(services, (s) => s.weight)]
heaviest: max(services, (s) => s.weight).name
total: sum([s.weight for s in services])
privileged: some(flatten([s.ports for s in services]), (p) => p < 1024)
first-two: slice(range(10), 0, 2)
last-two: slice(range(10), -2)
countdown: range(5, 0, -2)
```

renders as:

**Expected output** <!-- example: sequences output app.yak -->

```yaml
ports:
  - 80
  - 443
  - 8080
by-weight:
  - api
  - jobs
  - web
heaviest: web
total: 6
privileged: true
first-two:
  - 0
  - 1
last-two:
  - 8
  - 9
countdown:
  - 5
  - 3
  - 1
```

A key that answers a sequence sorts by several things at once, here by
weight and then by name:

**Template: `app.yak`** <!-- example: sort-keys template app.yak -->

```yaml
let services = [
  {name: "web", weight: 2},
  {name: "api", weight: 1},
  {name: "jobs", weight: 2},
]

ranked: [s.name for s in sort(services, (s) => [s.weight, s.name])]
```

renders as:

**Expected output** <!-- example: sort-keys output app.yak -->

```yaml
ranked:
  - api
  - jobs
  - web
```

### Mappings

`keys`, `values`, `items`, `pick`, `omit`, `visible`, `hidden` and `merge`
work on mappings. `hidden` keeps the `::` entries and `visible` keeps the
rest. The hidden entries stay hidden, but `keys` can still list them:

**Template: `app.yak`** <!-- example: mappings template app.yak -->

```yaml
let labels = {app: "web", tier: "frontend", team:: "platform"}

names: keys(visible(labels))
hiddenNames: keys(hidden(labels))
selector: pick(labels, ["app", "tier"])
rest: omit(labels, ["app"])
pairs: items(pick(labels, ["app"]))
```

renders as:

**Expected output** <!-- example: mappings output app.yak -->

```yaml
names:
  - app
  - tier
hiddenNames:
  - team
selector:
  app: web
  tier: frontend
rest:
  tier: frontend
pairs:
  - - app
    - web
```

A `let` of the same name as a built-in shadows it, so a template that
already uses one of these names keeps working.

## 17. Destructuring

`items` hands out `[key, value]` pairs, and taking them apart has its own
syntax. A binding can name the items of a sequence instead of the sequence,
and `_` skips an item:

**Template: `app.yak`** <!-- example: destructuring template app.yak -->

```yaml
let pair = ["web", 8080]
let name, port = pair
let host, _ = ["registry.example.com", "latest"]

service: "\(name):\(port)"
registry: host
```

renders as:

**Expected output** <!-- example: destructuring output app.yak -->

```yaml
service: web:8080
registry: registry.example.com
```

The outer brackets of a pattern may be left out, so `let name, port = pair`
is the same as `let [name, port] = pair`. The sequence has to hold exactly
as many items as the pattern names.

Patterns also work in a function's parameters, where the brackets are
required, and in a comprehension's loop variable, which is where `items`
shines:

**Template: `app.yak`** <!-- example: patterns template app.yak -->

```yaml
let address([host, port], scheme = "https") = "\(scheme)://\(host):\(port)"
let limits = {cpu: 2, memory: 512}

endpoint: address(["web.example.com", 443])
doubled: {(k): v * 2 for k, v in items(limits)}
large: [k for [k, v] in items(limits) if v > 100]
```

renders as:

**Expected output** <!-- example: patterns output app.yak -->

```yaml
endpoint: https://web.example.com:443
doubled:
  cpu: 4
  memory: 1024
large:
  - memory
```

## 18. Modules and the standard library

### Your own modules

Every `.yak` file is a module that another can `import`, and so is every
`.yakl` file: a library, which is only ever imported, so rendering one is an
error. Hidden entries are part of a module's value, which is how a module
hands out a function without rendering it. Save this as `lib/labels.yakl`:

**Library: `lib/labels.yakl`** <!-- example: modules library lib/labels.yakl -->

```yaml
let team = "platform"

standard:: (app) => {app: app, team: team}
```

The import path is dotted and resolves from the importing file's directory,
and the module is bound under the last segment of its path. Import it from a
template beside `lib/`:

**Template: `app.yak`** <!-- example: modules template app.yak -->

```yaml
import lib.labels

metadata:
  labels: labels.standard("web")
```

which renders as:

**Expected output** <!-- example: modules output app.yak -->

```yaml
metadata:
  labels:
    app: web
    team: platform
```

`import shared = lib.labels` picks a different name, and an
`import { ... }` block takes several imports at once.

A file that belongs to no package (section 20) can also import a module by its
file path, quoted. It names the file beneath the importing file's directory,
extension included, and takes a name. Strict mode does not allow it, so the
template is rendered with `--strict=false`:

**Template (`--strict=false`): `path-import.yak`** <!-- example: modules template-nonstrict path-import.yak -->

```yaml
import labels = "lib/labels.yakl"

metadata:
  labels: labels.standard("web")
```

### The standard library

Beyond the built-ins of section 16, the standard library lives in modules
whose paths begin with `std`: `std.strings`, `std.json`, `std.yaml`,
`std.base64`, `std.hash`, `std.regex`, `std.math`, `std.path`, `std.files`,
`std.gotemplate`, `std.cidr`, `std.semver`, `std.random` and `std.env`. Given
this context:

**Context file: `context.yaml`** <!-- example: stdlib context context.yaml -->

```yaml
name: "  Shop  "
hosts: a.example.com,b.example.com
image: ghcr.io/example/shop:1.4.2
```

the template

**Template: `app.yak`** <!-- example: stdlib template app.yak -->

```yaml
import { std.strings, std.json, std.regex, std.hash }

let config = {name: strings.lower(strings.trim($$.name)), ports: [80, 443]}

name: config.name
hosts: strings.split($$.hosts, ",")
version: regex.find($$.image, r"\d+\.\d+\.\d+")
annotations:
  config: json.encode(config)
  checksum: hash.sha256(json.encode(config))
```

renders as:

**Expected output** <!-- example: stdlib output app.yak -->

```yaml
name: shop
hosts:
  - a.example.com
  - b.example.com
version: 1.4.2
annotations:
  config: '{"name":"shop","ports":[80,443]}'
  checksum: 6233995587e8b3290a28d0c96f35ab4ea89c5b01000efdfbd4dc39a5449923e0
```

`std.files` reads a text file from beside the file that calls `read`, and `std.gotemplate`
renders one as a Go template with data computed in yak, so a configuration
file in another format can end up inside a value:

**Template snippet (requires an external file): `app.yak`** <!-- example: go-template snippet app.yak -->

```yaml
import { std.files, std.gotemplate }

"nginx.conf": gotemplate.render(files.read("nginx.conf.tmpl"), {name: $$.name})
```

[STDLIB.md](STDLIB.md) lists every function in every module.

### Strict mode

Rendering is strict by default: the same template, context and files always
produce the same output, so a rendered diff stays meaningful and a template is
safe to re-render in a GitOps loop. Only these things differ between the modes:

| | Strict (the default) | `--strict=false` |
| --- | --- | --- |
| `std.random` | Importing it is an error. | Available. |
| `std.env` | Importing it is an error. | Available. |
| `std.files` | Reads only beneath the directory of the file calling it. | Reads any path, absolute or relative. |
| `import name = "path.yak"` | Importing it is an error. | Available outside a package. |

An import is a binding, so the `std.random` error comes when the import is
first used rather than where it is written:

```console
yak: app.yak:1:8: module "std.random" can answer differently on every rendering, which strict mode does not allow; render with --strict=false to use it
```

In strict mode, `std.files` refuses an absolute path, a path that climbs out
with `..`, and a symbolic link that leads outside the directory:

**Intentional error: `app.yak`** <!-- example: strict-files error app.yak -->

```yaml
import std.files

hosts: files.read("/etc/hosts")
```

<!-- example: strict-files diagnostic app.yak -->

```console
yak: app.yak:3:19: "read" cannot read "/etc/hosts" in strict mode, which reads only beneath the directory of the file calling it; render with --strict=false to read anywhere
```

Both errors say how to turn strict mode off. That is a choice about the run,
not the template, and a template can read it as `$yak.strict`.

## 19. Schemas

A schema says what a value may hold, and fills in the fields a mapping leaves
out. `schema` declares one, and a tag, `!Name`, checks a value against it:

**Template: `app.yak`** <!-- example: port-schema template app.yak -->

```yaml
schema Port =
  name: string
  number: integer
  protocol: "TCP" | "UDP" = "TCP"

ports:
  - !Port {name: "http", number: 8080}
  - !Port {name: "dns", number: 53, protocol: "UDP"}
```

renders as:

**Expected output** <!-- example: port-schema output app.yak -->

```yaml
ports:
  - name: http
    number: 8080
    protocol: TCP
  - name: dns
    number: 53
    protocol: UDP
```

`"TCP" | "UDP"` takes either string, and `= "TCP"` is the default for a port
that leaves it out. A value that does not fit is an error at the value, as
when the first port is written `{name: "https", number: "443"}`:

```console
$ yak render ports.yak
yak: ports.yak:7:35: field "number" of schema "Port" expects integer, found "443"
```

So is a field the schema does not declare, which catches a misspelling such
as `{name: "ssh", numbr: 22}`:

```console
yak: ports.yak:7:32: schema "Port" has no field "numbr"; it declares "name", "number", "protocol"
```

The built-in types are `any`, `boolean`, `integer`, `float`, `string`,
`sequence`, `mapping` and `function`, and all but `any` and `float` have a
short name: `bool`, `int`, `str`, `seq`, `map` and `func`. `sequence[T]`, or
`seq[T]`, takes a sequence whose every item is a `T`:

**Template: `app.yak`** <!-- example: listener-schema template app.yak -->

```yaml
schema Listener =
  ports: seq[int]
  hosts: sequence[str]

web: !Listener {ports: [80, 443], hosts: ["web.example.com"]}
```

renders as:

**Expected output** <!-- example: listener-schema output app.yak -->

```yaml
web:
  ports:
    - 80
    - 443
  hosts:
    - web.example.com
```

A diagnostic names a type in full whichever name the schema wrote, so a port
written `"443"` is reported as:

```console
yak: listener.yak:5:29: field "ports[1]" of schema "Listener" expects integer, found "443"
```

A tuple type, in brackets, takes a sequence of exactly as many items, each of
its own type:

**Template: `app.yak`** <!-- example: tuple template app.yak -->

```yaml
schema Endpoint = [str, int]

primary: !Endpoint ["web.example.com", 443]
```

renders as:

**Expected output** <!-- example: tuple output app.yak -->

```yaml
primary:
  - web.example.com
  - 443
```

A sequence of another length is an error, as when a line
`backup: !Endpoint ["backup.example.com", 443, "tls"]` is added:

```console
yak: endpoints.yak:4:19: schema "Endpoint" expects 2 items, found 3
```

A tuple may hold a single type: `[int]` takes exactly one integer, while
`seq[int]` takes any number of them.

### Defaults, checks and optional fields

A default can read the mapping it fills in through `.`, `if` adds a check to
a type, `(string): string` types the keys of a mapping that declares none,
and `:?` marks a field that may be left out:

**Template: `app.yak`** <!-- example: schema-defaults template app.yak -->

```yaml
let positive = (n) => n > 0

schema Service =
  name: string
  replicas: integer if positive = 1
  host: string = "\(.name).svc.cluster.local"
  labels: {(string): string} = {}
  selector:? mapping

web:
  !Service
    name: "web"
    replicas: 3
api: !Service {name: "api", labels: {team: "platform"}}
```

renders as:

**Expected output** <!-- example: schema-defaults output app.yak -->

```yaml
web:
  name: web
  replicas: 3
  host: web.svc.cluster.local
  labels: {}
api:
  name: api
  labels:
    team: platform
  replicas: 1
  host: api.svc.cluster.local
```

The defaults follow the fields that were written. A tag on its own line
applies to the indented block below it, as `web` shows. It can also go
beside the key, as `web: !Service`, or at the start of the document.

### Open schemas

A schema is closed: every key needs a field. `schema*` declares an open one,
which lets other keys through. `<<` merges another schema's fields in, and a
`schema { ... }` block declares several at once:

**Template: `app.yak`** <!-- example: open-schema template app.yak -->

```yaml
schema {
  Tier = "gold" | "silver"
  Service = {name: string, tier: Tier = "silver"}
}
schema* LooseService =
  <<: Service

strict: !Service {name: "web", tier: "gold"}
loose: !LooseService {name: "batch", schedule: "@daily"}
```

renders as:

**Expected output** <!-- example: open-schema output app.yak -->

```yaml
strict:
  name: web
  tier: gold
loose:
  name: batch
  schedule: '@daily'
  tier: silver
```

### Checking the context

`schema $$` checks the context before anything reads it, and the defaults it
fills in are what `$$` answers everywhere. An open one leaves room for the
fields it does not mention:

**Context file: `context.yaml`** <!-- example: context-schema context context.yaml -->

```yaml
env: prod
```

**Template: `app.yak`** <!-- example: context-schema template app.yak -->

```yaml
schema* $$ =
  env: "dev" | "prod"
  replicas: integer = 1

env: $$.env
replicas: $$.replicas
```

With a context of `{env: prod}` that renders as:

**Expected output** <!-- example: context-schema output app.yak -->

```yaml
env: prod
replicas: 1
```

and a context file that gets it wrong is reported against the schema:

```console
$ yak render app.yak -c qa.yaml
yak: app.yak:1:9: field "env" of the context expects "dev" or "prod", found "qa"
```

`schema $` checks the document itself the same way.

### Schemas from a module

The schemas at the top of a module are there for whoever imports it. Save
this as `lib/k8s.yakl`:

**Library: `lib/k8s.yakl`** <!-- example: module-schema library lib/k8s.yakl -->

```yaml
schema Metadata =
  name: string
  labels: {(string): string} = {}

schema Deployment =
  metadata: Metadata
  image: string
  replicas: integer = 1
```

and tag with the module's name in front:

**Template: `app.yak`** <!-- example: module-schema template app.yak -->

```yaml
import lib.k8s

web: !k8s.Deployment
  metadata: {name: "web"}
  image: "nginx:1.27"
```

which renders as:

**Expected output** <!-- example: module-schema output app.yak -->

```yaml
web:
  metadata:
    name: web
    labels: {}
  image: nginx:1.27
  replicas: 1
```

The nested `metadata` is checked against `Metadata` and gets its defaults
too. [The spec](SPEC.md#schemas) has every type and the exact rules of when
a value is checked.

### Matching on types

`match` picks a value by the type of another. Each `case` names a type, and
the first one the value matches gives the answer. `as` names what was
matched, and so may each item of a tuple:

**Template: `app.yak`** <!-- example: match template app.yak -->

```yaml
schema Service =
  name: str
  port: int = 80

let target(t) = match t
  case str as host then "\(host):80"
  case [str as host, int as port] then "\(host):\(port)"
  case Service as svc then "\(svc.name).svc:\(svc.port)"
  else "unknown"

targets:
  - target("web.example.com")
  - target(["db.example.com", 5432])
  - target({name: "api"})
  - target(42)
```

renders as:

**Expected output** <!-- example: match output app.yak -->

```yaml
targets:
  - web.example.com:80
  - db.example.com:5432
  - api.svc:80
  - unknown
```

`svc` holds the service with its default port filled in. A case matches only
if every field and item fits, so it never picks a case that would fail later.
It checks a mapping's fields in input order and stops at the first mismatch.
Without an `else`, a value that no case matches gives `null`.

## 20. Packages

A directory with a `yak.pkg` at its root is a package, which is how
libraries such as `lib/k8s.yakl` are shared. `yak package init` makes the current
directory one, with a `yak.pkg` like this:

**Package file: `yak.pkg`** <!-- example: package-init package yak.pkg -->

```yaml
package:
  name: web
  version: 0.1.0
dependencies: []
```

Inside a package an import path resolves from the package root rather than
from the importing file, so every file in the package names a library the
same way. The `dependencies` of a `yak.pkg` list other packages, each with
the `name` it is imported under and its `source`;
[YAKPKG.md](YAKPKG.md#dependencies) describes them. A package can come from a git
repository or an OCI registry:

```console
$ yak add git+https://github.com/acme/lib.git
$ yak add oci://ghcr.io/acme/labels --version '~2.0'
```

adds each under the name its own `yak.pkg` gives it, with the versions it
accepts, `^` of the highest release unless `--version` says otherwise:

**Package file: `yak.pkg`** <!-- example: package-add package yak.pkg -->

```yaml
package:
  name: web
  version: 0.1.0
dependencies:
  - name: lib
    source: git+https://github.com/acme/lib.git
    version: ^1.4.0
  - name: labels
    source: oci://ghcr.io/acme/labels
    version: ~2.0
```

A version is picked from the repository's tags, the highest that every
package depending on it accepts, vendored into `vendor/`, and pinned in
`yak.lock` with its commit or digest. After a fresh checkout, `yak sync`
vendors the same ones again, and `yak sync --update` moves them to the
highest versions accepted. `yak package build` and
`yak package push oci://ghcr.io/acme/web` publish a package for others to
add.

By default `yak render` given the package directory renders every template in it at
its path, so `deploy/app.toml.yak` writes `build/deploy/app.toml`, and
leaves the libraries out. Adding a dependency does not render it:

```console
$ yak render . --output-dir build
```

A package can shape the context its templates read, as a Helm chart carries
its `values.yaml`. `hooks.context` names a template that is evaluated
against the `-c` files, and what it renders is the `$$` of every template in
the package:

**Package file: `yak.pkg`** <!-- example: package-context package yak.pkg -->

```yaml
package:
  name: web
hooks:
  context: _context.yak
  outputs: _outputs.yak
dependencies:
  - name: cache
    source: ../redis
```

By convention the hooks live beside `yak.pkg` and start with `_`. Only the
paths in `hooks` matter. `_context.yak` can fill in defaults, choose
them by what the context says, and check the context with a schema once for
the whole package:

**Context file: `prod.yaml`** <!-- example: package-context context prod.yaml -->

```yaml
env: prod
```

**Template: `_context.yak`** <!-- example: package-context template _context.yak -->

```yaml
schema* $$ =
  env: "staging" | "prod" = "staging"

replicas: if $$.env == "prod" then 5 else 1
<<: $$
```

A template in the package reads the result:

**Template: `app.yak`** <!-- example: package-context template app.yak -->

```yaml
replicas: $$.replicas
env: $$.env
```

rendered with `-c prod.yaml`, where `prod.yaml` holds `{env: prod}`:

**Expected output** <!-- example: package-context output app.yak -->

```yaml
replicas: 5
env: prod
```

The `<<: $$` comes last, so a `-c` file can still set `replicas` itself.
`yak render _context.yak -c prod.yaml` shows the context the templates read,
and `--skip-package-context` renders them with the `-c` files alone.

A dependency's context file works the same way for its own modules. It is
evaluated against the context of the template that imports it, so `web` can
import a library with `env: prod` in its `$$`, and the library's context file
fills in its defaults around that rather than around the `-c` files.

The second hook, `hooks.outputs`, chooses what to render. Here `app.yak`
always renders, but only production gets a cache:

**Template: `_outputs.yak`** <!-- example: package-context template _outputs.yak -->

```yaml
- template: "app.yak"
- if $$.env == "prod" then {dependency: "cache", context: {replicas: $$.replicas}}
```

`yak render _outputs.yak -c prod.yaml` shows the plan:

**Expected output** <!-- example: package-context output _outputs.yak -->

```yaml
- template: app.yak
- dependency: cache
  context:
    replicas: 5
```

Rendering the package writes `app.yaml` and renders Redis beneath `cache/`
with its own hooks. In staging the second item is `null`, which the plan
ignores. The plan is the whole list, so use an entry like
`{glob: "deploy/**/*.yak"}` to include a group of templates.

## 21. Output formats

The same template can render JSON, JSONC, KYAML, TOML and more. `-f` picks
one, or else the name of the output file or the template does:
`app.toml.yak` renders TOML. Comments reach every format with room for them.
The template from [section 9](#9-comments), rendered with `-f jsonc`:

**Expected output** <!-- example: comments output-jsonc app.yak -->

```jsonc
{
  // The public face of the service.
  "service": {
    "name": "web", // and its DNS label
    "port": 8080
  },
  // Where everything lands.
  "placement": "us-east-1"
}
```

and with `-f toml`:

**Expected output** <!-- example: comments output-toml app.yak -->

```toml
# Where everything lands.
placement = "us-east-1"

# The public face of the service.
[service]
name = "web" # and its DNS label
port = 8080
```

A template can tell which format it is rendering from `$yak.format`, which
is always the format's own name: `-f hujson` gives `jwcc`, and an output
file ending in `.yml` gives `yaml`.

**Template: `format.yak`** <!-- example: format template format.yak -->

```yaml
note: "rendered as \($yak.format)"
```

rendered with `-f hujson`:

**Expected output** <!-- example: format output-jwcc format.yak -->

```jsonc
{
  "note": "rendered as jwcc",
}
```

A format that cannot hold what the template produced refuses it: JSON takes
only one document, and TOML has no `null`. [CLI.md](CLI.md#output-formats)
lists every format and the flags for writing output to files.

### Information about the rendering

`$yak.format` is one of the builtin variables that describe the rendering
rather than the document. `$filepath`, `$workdir` and the rest of `$yak` are
others, which is enough for a provenance note:

**Template: `app.yak`** <!-- example: provenance template app.yak -->

```yaml
note: "rendered from \($filepath) by yak \($yak.version)"
```

[The spec](SPEC.md#builtin-variables) lists every builtin variable.

## 22. Putting it together

Here is a Deployment and a Service for Kubernetes, rendered from two layered
context files. The base file, `base.yaml`, describes the application:

**Context file: `base.yaml`** <!-- example: deployment context base.yaml -->

```yaml
app: shop
component: web
env: staging

image:
  repo: ghcr.io/example/shop
  tag: "1.4.0"

ports:
  - name: http
    number: 8080

resources:
  cpu: 250m
  memory: 256Mi
```

and `prod.yaml` overrides what production changes:

**Context file: `prod.yaml`** <!-- example: deployment context prod.yaml -->

```yaml
env: prod
replicas: 5

image:
  tag: 1.4.0-rc.2

ports:
  - name: http
    number: 8080
  - name: metrics
    number: 9090

annotations:
  owner: platform
```

The template, `deployment.yak`, uses most of what this tour covered:

**Template: `app.yak`** <!-- example: deployment template app.yak -->

```yaml
## Render with:
##   yak render deployment.yak -c base.yaml -c prod.yaml

schema* $$ =
  app: string
  component: string
  env: "staging" | "prod"
  replicas: integer = 3
  ports: sequence[{name: string, number: integer}]

let {
  name = "\($$.app)-\($$.component)"
  image = "\($$.image.repo):\($$.image.tag)"
  prod = $$.env == "prod"
}

let labels =
  app: $$.app
  component: $$.component
  env: $$.env

# Rendered by yak. Edit the template rather than this file.
apiVersion: "apps/v1"
kind: "Deployment"
metadata:
  name: name
  labels: labels
  annotations:? nempty($$?.annotations)
spec:
  replicas: if prod then $$.replicas else 1
  selector:
    matchLabels: labels
  template:
    metadata:
      labels: labels
    spec:
      containers:
        - name: $$.component
          image: image
          ports: [{name: p.name, containerPort: p.number} for p in $$.ports]
          env:
            - name: "APP_ENV"
              value: $$.env
            - name: "LOG_LEVEL"
              value: if prod then "info" else "debug"
          resources:
            requests: $$.resources
            ## Production gets the headroom; everywhere else runs on what
            ## it requested.
            limits: if prod then $$.resources << {memory: "1Gi"} else $$.resources
---
let name = "\($$.app)-\($$.component)"

apiVersion: "v1"
kind: "Service"
metadata:
  name: name
  labels:
    app: $$.app
    component: $$.component
spec:
  selector: $.metadata.labels
  ports: [{name: p.name, port: p.number, targetPort: p.name} for p in $$.ports]
```

```console
$ yak render deployment.yak -c base.yaml -c prod.yaml
```

renders as:

**Expected output** <!-- example: deployment output app.yak -->

```yaml
# Rendered by yak. Edit the template rather than this file.
apiVersion: apps/v1
kind: Deployment
metadata:
  name: shop-web
  labels:
    app: shop
    component: web
    env: prod
  annotations:
    owner: platform
spec:
  replicas: 5
  selector:
    matchLabels:
      app: shop
      component: web
      env: prod
  template:
    metadata:
      labels:
        app: shop
        component: web
        env: prod
    spec:
      containers:
        - name: web
          image: ghcr.io/example/shop:1.4.0-rc.2
          ports:
            - name: http
              containerPort: 8080
            - name: metrics
              containerPort: 9090
          env:
            - name: APP_ENV
              value: prod
            - name: LOG_LEVEL
              value: info
          resources:
            requests:
              cpu: 250m
              memory: 256Mi
            limits:
              cpu: 250m
              memory: 1Gi
---
apiVersion: v1
kind: Service
metadata:
  name: shop-web
  labels:
    app: shop
    component: web
spec:
  selector:
    app: shop
    component: web
  ports:
    - name: http
      port: 8080
      targetPort: http
    - name: metrics
      port: 9090
      targetPort: metrics
```

Drop `-c prod.yaml` to render the staging variant: one replica, debug
logging, no annotations, and limits equal to the requests. A context whose
`env` is neither `staging` nor `prod`, or whose port has no `number`, is
refused by the schema before anything renders.

That is the whole language as it stands today. [SPEC.md](SPEC.md) has the
exact rules for everything shown here.

# Appendix

## A1. Yakspec files

A release often renders several packages, each against its own context and
into its own place. Rather than a script of `yak render` commands, a spec
file, named `NAME.yakspec`, says it in one place. `yak spec init` writes
`release.yakspec` to start from. Next to two packages, `web` and `db`:

**Spec file (requires the packages described below): `release.yakspec`** <!-- example: release spec release.yakspec -->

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

A spec file is written in yak, so it can read the environment with `std.env`,
but it belongs to no package and nothing imports it. The top-level `context`
is what every package renders against, and a package's own `context` merges
over it, so `web` reads `replicas: 4` and `db` reads `replicas: 2`. A
`source` is a directory relative to the spec file, or a git or OCI package
that names its [ref](SPEC.md#remote-packages), such as
`oci://ghcr.io/acme/web:1.4.0`.

Each package's outputs go beneath a directory named for it in `output`,
which defaults to `build`, laid out as [rendering the package](#20-packages)
alone lays them out:

```console
$ DEPLOY_ENV=prod yak spec render release.yakspec
```

writes:

```text
build/web/service.yaml
build/web/deploy/app.toml
build/db/db.yaml
```

`build/web/deploy/app.toml`, rendered from `deploy/app.toml.yak`, is TOML:

```toml
region = "eu-west-1"
log_level = "info"
```

The spec file sets every option itself, such as `format`, `strict` and
`skipSchemaChecks`, so `yak spec render` takes no flags.
[YAKSPEC.md](YAKSPEC.md#keys) lists every key.

# CLI

```
toki <command> [flags]
```

| Command | What it does |
| --- | --- |
| [`init`](#init) | Creates the localization bundle. |
| [`add`](#add) | Adds catalogs for locales to the bundle. |
| [`generate`](#generate-and-lint) | Extracts texts from the source code and generates the localization bundle. |
| [`lint`](#generate-and-lint) | Checks the source code and the catalogs without writing any files. |
| [`list`](#list) | Lists the messages of the catalogs, by default those to translate. |
| [`apply`](#apply) | Checks translations and writes them into the catalogs. |
| [`draft`](#draft) | Checks translations and writes them into the catalogs as drafts. |
| [`edit`](#edit) | Opens the translation editor. |
| [`repair`](#repair) | Rewrites the messages of the default locale that disagree with their TIK. |
| [`version`](#version) | Prints version information. |
| `help` | Prints the usage of a command. |

`toki help` lists the commands. `toki help <command>` and `toki <command> -h` print the usage of a command.

Run toki anywhere in a Go module. It finds the module by the nearest `go.mod` in the current directory or above it, and `-b`, the path to the bundle package, is relative to the module. A `//go:generate toki generate` directive works in any package. Positions in the output are relative to the module too, as `cmd/app/net.go:18:9`.

## init

```sh
toki init -l en
```

`toki init` creates the [bundle package](../2-guide/2-bundle-files.md) with the catalog of the default locale and the [domain](../2-guide/1-domains.md) file `.tokidomain.yml` in the module root, and adds the import of the bundle package to the main packages. When the bundle exists, it leaves it alone.

It also writes the [skills for AI coding agents](../2-guide/3-ai-agents.md) to `.claude/skills/` and `.agents/skills/`, on every run. Rerun it after upgrading toki to update them.

| Flag | What it does |
| --- | --- |
| `-l locale` | The default locale of the texts in the source code, in non-und BCP 47. Required to create the bundle. Once it exists, it must match the default locale of the bundle. |
| `-b path` | The path to the bundle package relative to the module. Default: `tokibundle`. |
| `-ai-skills` | Writes the skills for AI coding agents. Default: `true`. Turn it off with `-ai-skills=false`. |

## add

```sh
toki add de fr pt-BR
```

`toki add` creates a catalog for each locale, with every message blank, and regenerates the bundle. It skips the locales that have a catalog. `-b` sets the path to the bundle package.

## generate and lint

`toki generate` scans the Go module for TIKs, adds new messages to the catalogs, removes the messages that the source code no longer uses and generates the [bundle package](../2-guide/2-bundle-files.md). `toki lint` runs the same checks without writing any files. It fails with "bundle is out of date" when the catalogs lack a new or changed TIK or a message of the default locale is blank, on which the bundle would panic. Both fail with "bundle not found" until [`toki init`](#init) has created the bundle.

Both log only problems and the changes that `toki generate` makes, such as a changed or removed TIK. For the completeness of each catalog, run [`toki list -summary`](#summary).

| Flag | What it does |
| --- | --- |
| `-b path` | The path to the bundle package relative to the module. Default: `tokibundle`. |
| `-require-complete` | Fails if a catalog has blank messages or messages that lack plural or select options. |
| `-stat` | Logs a summary at the end: the number of TIKs and the completeness of each catalog. Both commands also log it when `-require-complete` fails. |
| `-json` | Prints the result as JSON to stdout, and the logs and errors as JSON to stderr. An error that stops the scan leaves no result. The result takes one line unless stdout is a terminal. |
| `-q` | Logs only errors. Not with `-v` or `-stat`. |
| `-v` | Logs more details, among them the options that each message lacks. |

Every TIK in the module goes into the bundle package that `-b` names. Each main package that uses TIKs, in its own files or through the packages it imports, must import the bundle package, whose import registers its catalogs. Tests may leave it out. When [`toki init`](#init) creates the bundle package, it adds the import to the file that declares `func main` in each main package.

Toki scans the packages that the current build configuration includes. TIKs in files that build constraints leave out, as a file with `//go:build windows` on macOS, stay unseen, and `toki generate` removes their messages. `GOOS`, `GOARCH` and `GOFLAGS=-tags=…` change what Toki scans.

### Changed TIKs

A changed TIK gets a new message ID. `toki generate` removes the message of the old TIK from every catalog and adds a message for the new one, blank in the catalogs of other locales. Where the old and the new TIK have equal or similar text, as after a typo fix or a move into another domain, the new message keeps the [drafts](#draft) of the old one and its translations as outdated. The bundle treats an outdated message as [blank](../2-guide/2-bundle-files.md#editing-translations) until [`toki apply`](#apply) or [`toki edit`](#edit) confirms or replaces its translation. Both commands log each changed TIK:

```
[INFO] changed TIK: its translations are outdated
locales: "de, fr"
position: "cmd/app/net.go:18:9"
previous-source: "Couldn't conect to {var0}."
source: "Couldn't connect to {var0}."
```

Only the TIKs that one run removes and adds pair up, each with the removed TIK of the most similar text. Toki compares the source messages without their ICU syntax and the plural and select options that a TIK doesn't write. Their similarity is 1 minus their edit distance by the length of the longer one, and it takes at least 0.5 to pair them. When a run removes and adds so many TIKs that comparing each with each would take more than about a second, only TIKs of equal text pair.

A removed TIK that no new TIK replaces takes its translations and [drafts](#draft) along. Both commands log each such TIK with the locales whose translations or drafts `toki generate` deletes:

```
[WARN] removed TIK: its translations are deleted
id: "msg3a78acaba52ae449"
locales: "de, fr"
source: "Saved"
```

With `-json`, `removed` in the result lists every removed TIK with its `id`, its `source` and these `locales`. The `source` is blank for a message that the catalog of the default locale lacks, as after a merge. `toki lint` reports the same without deleting anything: run it before `toki generate` to see which translations a change deletes.

Both fail when a message adds or leaves out an argument of its TIK, or changes its type or style, with the exceptions that [`toki apply`](#apply) lists. The bundle would render such a message wrong or panic. Both also fail when a message has a plural option that its locale doesn't have, as `few` in German, or a select option that its argument doesn't allow, as `neutral` for the gender of a name, which the bundle would never choose, and when a message has an ICU syntax error, as a missing brace. They log the locale and ID of each such message with the error, and [`toki list -status invalid`](#list) lists them:

```
[ERROR] unknown argument {var1}, use {var0}
id: "msg3a78acaba52ae449"
locale: "de"
[ERROR] argument var0: invalid option "few"
id: "msgbe2fefc496f64dfb"
locale: "de"
```

`toki generate` still adds new TIKs to the catalogs and removes old ones, but it leaves the Go bundle unchanged until you fix the messages, as with [`toki apply`](#apply).

## list

`toki list` lists the messages that still need translating: the blank ones, the [outdated](#changed-tiks) ones, the invalid ones and those that lack plural or select options. An invalid message adds or leaves out an argument of its TIK, has a plural or select option that isn't allowed or has a syntax error, which makes `toki generate` fail. By default it lists the first 50 of every catalog and domain, sorted by locale and position. Run it after `toki generate` has added the TIKs to the catalogs.

| Flag | What it does |
| --- | --- |
| `-locale locales` | Lists only these comma-separated locales, as `de,fr`. |
| `-domain names` | Lists only these comma-separated domains, by full name, as `toki.cli` for the domain `cli` in `toki`. `toki.*` adds the subdomains of `toki`. |
| `-path paths` | Lists only the TIKs called in these comma-separated files and directories of the module, relative to the current directory or absolute. |
| `-id ids` | Lists only the messages with these comma-separated IDs. |
| `-status statuses` | Lists only these comma-separated statuses: `blank`, `outdated`, `invalid`, `incomplete` or `complete`. Default: `blank,outdated,invalid,incomplete`. |
| `-drafts` | Lists only the messages with a [draft](#draft), of every status unless `-status` is set. |
| `-match regexp` | Lists only the messages whose source, translation or [draft](#draft) matches the [regular expression](https://pkg.go.dev/regexp/syntax). |
| `-sort keys` | Sorts by these comma-separated keys: `locale`, `position` of the first call, `id`, `domain` or `status`. A `-` reverses a key, as `-status`. Ties fall back to `locale`, then `position`. Default: `locale,position`. |
| `-offset n` | Skips the first `n` messages, with `-json` TIKs. |
| `-limit n` | Lists at most `n` messages, with `-json` TIKs, `0` for all. Default: `50`. |
| `-format format` | Prints each message in this format. See [Format](#format). |
| `-summary` | Prints the counts of each locale instead, with `-summary=domain` of each domain and locale. See [Summary](#summary). |
| `-json` | Prints JSON that groups the messages by TIK, with `-json=fields` only these comma-separated fields. See [JSON](#json). |
| `-b path` | The path to the bundle package relative to the module. Default: `tokibundle`. |

`-summary` and `-json` also take their value after a space, as `-json id,source`.

Each message gets a line with its status, locale, ID and first position, then its text, its errors, the options it lacks and its [draft](#draft), indented:

```
BLANK ru msgbe2fefc496f64dfb cmd/app/copy.go:42:15:
  "{var0, plural, one {# file} other {# files}} copied."
INCOMPLETE ru msg4a7f2c9e81d05b36 cmd/app/lines.go:7:9:
  "{var0, plural, one {# строка} other {# строки}}"
  missing options "few", "many"
  draft: "{var0, plural, one {# строка} few {# строки} many {# строк} other {# строки}}"
OUTDATED ru msg7d20c4e9a1b85f36 cmd/app/net.go:18:9:
  "Не удалось подключиться к {var0}."
  source changed: "Couldn't conect to {var0}." → "Couldn't connect to {var0}."
INVALID ru msg90bf6c6032c4f138 cmd/app/greet.go:9:12:
  "Привет, {name}!"
  unknown argument {name}, use {var0}, {var0, select, ...}, {var0_gender, select, ...}
  missing argument {var0}
4 messages to translate
```

A blank message shows its source message, an outdated one the translation of the old TIK and how the source message changed, and an invalid one why [`toki apply`](#apply) would reject it. When `-offset` or `-limit` leave out messages, a line after the count gives the `-offset` of the next ones. This finds every translation of a text:

```sh
toki list -status complete,incomplete -match '(?i)copied'
```

### Format

`-format` prints each message as text with fields in braces:

```sh
toki list -locale de -format '{status} {id} | {file}:{line}  {text}'
```

```
blank msgbe2fefc496f64dfb | cmd/app/copy.go:42  {var0, plural, one {# file} other {# files}} copied.
incomplete msg4a7f2c9e81d05b36 | cmd/app/lines.go:7  {var0, plural, one {# Zeile} other {# Zeilen}}
```

| Field | What it holds |
| --- | --- |
| `{status}`, `{locale}`, `{id}`, `{message}`, `{draft}`, `{source}`, `{previous-source}`, `{description}`, `{context}`, `{domain}` | As in [JSON](#json). `{status}` is always English. |
| `{missing}`, `{positions}`, `{plural-options}`, `{selectordinal-options}` | As in [JSON](#json), joined by `, `. |
| `{errors}` | As in [JSON](#json), joined by `; `. |
| `{position}` | The first call, as `file:line:column`. |
| `{file}`, `{line}`, `{column}` | The parts of `{position}`. |
| `{text}` | The translation, or the source message of a blank message. |

`:q` quotes a field with Go escapes, as `{text:q}`, which keeps a multi-line message on one line. In a terminal the fields are colored as in the default output. The count goes to stderr, which leaves stdout to the messages. A `{` without a `}` is text.

### Summary

`-summary` counts the selected messages by locale and status:

```sh
toki list -summary -domain toki.cli
```

```
LOCALE  BLANK  OUTDATED  INVALID  INCOMPLETE  COMPLETE  PROGRESS
de          3         0        0           0        85       96%
en          0         0        0           2        86       97%
ru          2         1        0           1        84       95%
Total       5         1        0           3       255       96%
```

`PROGRESS` is the share of complete messages, rounded down: 100% means done. A locale without selected messages shows `-`. `-summary` counts every status without paging, which makes `-status`, `-sort`, `-offset`, `-limit` and `-format` errors with it. With `-json`:

```json
{
  "blank": 5, "outdated": 1, "invalid": 0, "incomplete": 3, "complete": 255,
  "locales": [
    {"locale": "de", "blank": 3, "outdated": 0, "invalid": 0, "incomplete": 0, "complete": 85},
    {"locale": "en", "blank": 0, "outdated": 0, "invalid": 0, "incomplete": 2, "complete": 86},
    {"locale": "ru", "blank": 2, "outdated": 1, "invalid": 0, "incomplete": 1, "complete": 84}
  ]
}
```

`-summary=domain` gives each domain its own rows:

```sh
toki list -summary=domain -locale de,fr -domain 'toki.*'
```

```
DOMAIN       LOCALE  BLANK  OUTDATED  INVALID  INCOMPLETE  COMPLETE  PROGRESS
toki.cli     de          0         0        0           0        94      100%
toki.cli     fr          0         0        0           0        94      100%
toki.editor  de          0         0        0           3       194       98%
toki.editor  fr          5         0        0           0       192       97%
Total                    5         0        0           3       574       98%
```

With `-json`, each entry of `locales` gets a `domain`.

### JSON

`-json` prints the list for AI agents and other programs. It groups the selected messages by TIK: each TIK comes once, in the place of its first message, with its messages by locale. `total`, `-offset` and `-limit` count TIKs. The JSON takes one line unless stdout is a terminal.

```sh
toki list -json -locale de,ru -limit 2
```

```json
{
  "total": 37,
  "domains": {"toki.cli": "The output of toki, the command-line tool that Go developers run …"},
  "tiks": [
    {
      "id": "msgbe2fefc496f64dfb",
      "source": "{var0, plural, one {# file} other {# files}} copied.",
      "description": "Status line after a copy finishes.",
      "domain": "toki.cli",
      "positions": ["cmd/app/copy.go:42:15"],
      "messages": {
        "de": {"status": "blank", "plural-options": ["one", "other"]},
        "ru": {"status": "blank", "plural-options": ["one", "few", "many", "other"]}
      }
    },
    {
      "id": "msg4a7f2c9e81d05b36",
      "source": "{var0, plural, one {# line} other {# lines}}",
      "domain": "toki.cli",
      "positions": ["cmd/app/lines.go:7:9"],
      "messages": {
        "ru": {
          "status": "incomplete",
          "message": "{var0, plural, one {# строка} other {# строки}}",
          "missing": ["few", "many"]
        }
      }
    }
  ]
}
```

| Field | What it holds |
| --- | --- |
| `total` | The number of TIKs of the selected messages, before `-offset` and `-limit`. |
| `domains` | The descriptions of the domains of the listed TIKs. |
| `tiks` | The TIKs, with these fields. |
| `id` | The ID of the messages of the TIK. |
| `source` | The message of the default locale. |
| `description`, `context` | The comments above the calls and the context of the TIK. |
| `domain` | The domain of the TIK. |
| `positions` | The calls, as `file:line:column` relative to the module. |
| `messages` | The selected messages of the TIK by locale, with these fields. |
| `status` | `blank`, `outdated`, `invalid`, `incomplete` or `complete`. |
| `message` | The translation, for an outdated message the translation of the old TIK. |
| `draft` | The [draft](#draft) that isn't applied yet, which may be unfinished, invalid or empty. |
| `errors` | Why an invalid message is invalid, in English. |
| `missing` | The options that an incomplete message lacks. |
| `previous-source` | The message of the old TIK in the default locale, which the `message` of an outdated message translates. |
| `plural-options`, `selectordinal-options` | The options that a blank or outdated message needs in its locale for its `plural` and `selectordinal` arguments. |

Empty fields are left out. `-json=fields` keeps only these comma-separated fields, `domains` only with `domain` and `messages` only with one of its fields:

```sh
toki list -json=id,source -locale ru -limit 2
```

```json
{
  "total": 37,
  "tiks": [
    {"id": "msgbe2fefc496f64dfb", "source": "{var0, plural, one {# file} other {# files}} copied."},
    {"id": "msg4a7f2c9e81d05b36", "source": "{var0, plural, one {# line} other {# lines}}"}
  ]
}
```

`toki list` always succeeds. To fail a CI job on missing translations, use `toki lint -require-complete`.

## apply

`toki apply` checks translations, writes those that pass into the catalogs and regenerates the bundle. It reads them as JSON from the file it names or else from stdin: an object that maps the IDs that [`toki list`](#list) prints to objects that map locales to translations. It leaves the [drafts](#draft) for their authors to apply or discard, except a draft equal to its translation, which it deletes. Run it after `toki generate`.

```sh
toki apply <<'EOF'
{
  "msgbe2fefc496f64dfb": {
    "de": "{var0, plural, one {# Datei kopiert} other {# Dateien kopiert}}",
    "fr": "{var0, plural, one {# fichier copié} many {# de fichiers copiés} other {# fichiers copiés}}"
  },
  "msg3a78acaba52ae449": {"de": "Gespeichert"}
}
EOF
```

It also reads the JSON of [`toki list -json`](#json), with a translation in each `message`, and ignores its other fields. An outdated message holds the translation of the old TIK in `message`, which passing it on unchanged confirms. This confirms the outdated German messages whose source message contains "connect":

```sh
toki list -json -status outdated -locale de -match connect -limit 0 | toki apply
```

`-drafts` applies the [drafts](#draft) in the catalogs instead of reading translations. It runs the same checks and keeps the drafts that it rejects. An empty draft, which `toki edit` saves for a cleared translation, blanks its message. It rejects one of the default locale, which needs a message for every TIK. `-locale`, `-domain` and `-id` narrow it as they narrow `toki list`. This applies the German and French drafts:

```sh
toki apply -drafts -locale de,fr
```

| Flag | What it does |
| --- | --- |
| `-drafts` | Applies the drafts in the catalogs instead of reading translations. |
| `-locale locales` | With `-drafts`, applies only the drafts of these comma-separated locales, as `de,fr`. |
| `-domain names` | With `-drafts`, applies only the drafts of the TIKs of these comma-separated domains, by full name. `toki.*` adds the subdomains of `toki`. |
| `-id ids` | With `-drafts`, applies only the drafts of the messages with these comma-separated IDs. |
| `-json` | Prints the result as JSON. |
| `-b path` | The path to the bundle package relative to the module. Default: `tokibundle`. |

It rejects a message that:

- has a locale without a catalog, an unknown ID, no text, or a second entry in the input,
- changes a message of the default locale that its TIK fully determines,
- isn't valid ICU,
- adds or leaves out an argument of its TIK, or changes its type or style. A `{varN}` from `{text}` or `{name}` may also be a `{varN, select, ...}`. A `{name}` may leave out `{varN_gender, select, ...}`, or `{varN}` when it selects on the gender. An `{ordinal}` may be a `{varN, selectordinal, ...}`,
- lacks plural or select options that its language needs, or has options it doesn't.

It writes the other messages and lists the rejected ones:

```
REJECTED de msg90bf6c6032c4f138
  "Hallo {name}!"
  unknown argument {name}, use {var0}, {var0, select, ...}, {var0_gender, select, ...}
  missing argument {var0}
applied 1 message
```

`-json` prints the same as JSON, with the reasons in English:

```json
{
  "applied": 1,
  "rejected": [
    {
      "locale": "de",
      "id": "msg90bf6c6032c4f138",
      "message": "Hallo {name}!",
      "errors": [
        "unknown argument {name}, use {var0}, {var0, select, ...}, {var0_gender, select, ...}",
        "missing argument {var0}"
      ]
    }
  ]
}
```

`toki apply` fails when it rejects a message. With an out-of-date bundle, it writes nothing.

## draft

`toki draft` takes the input of [`toki apply`](#apply) and runs its checks, but writes the translations that pass as drafts, for people to review before they reach the bundle. A draft stays in the `x-draft` attribute of its message, which the bundle leaves out. [`toki edit`](#edit) shows the drafts to apply or discard, [`toki list -drafts`](#list) lists them and [`toki apply -drafts`](#apply) applies them. The `toki-translate` skill has AI agents draft their translations unless the user asks them to apply them.

```sh
toki draft <<'EOF'
{"msg3a78acaba52ae449": {"de": "Gespeichert", "fr": "Enregistré"}}
EOF
```

It also rejects the translation of a message that has another draft, which keeps the drafts of people and earlier runs until someone applies or discards them:

```
REJECTED de msg3a78acaba52ae449
  "Gespeichert"
  the message has another draft
drafted 1 message
```

A translation equal to the draft of its message, or to the message, passes and changes nothing. `-json` prints the result as JSON, with `drafted` in place of the `applied` of `toki apply`. `toki draft` doesn't regenerate the bundle, and fails when it rejects a message.

| Flag | What it does |
| --- | --- |
| `-json` | Prints the result as JSON. |
| `-b path` | The path to the bundle package relative to the module. Default: `tokibundle`. |

## edit

`toki edit` serves the translation editor on a free port of `127.0.0.1` and opens it in the browser that `BROWSER` names, or in the default one. The editor lists the TIKs of the module with their messages in every catalog and validates ICU messages while you type. It saves each edit right away as a draft in the `x-draft` attribute of its message. Applying drafts, one or all at once, makes them the messages and regenerates the bundle. It runs the checks of [`toki apply`](#apply) and keeps the drafts that fail them. It also shows the drafts of [`toki draft`](#draft). Run it after [`toki init`](#init) created the bundle.

Under an [outdated](#changed-tiks) message, the editor shows the source message and the translation of the old TIK. **Use Previous Translation** makes that translation the message.

| Flag | What it does |
| --- | --- |
| `-http addr` | Serves the editor on `addr` instead. |
| `-browser` | Opens the editor in the browser. Default: `true`. Turn it off with `-browser=false`. |
| `-b path` | The path to the bundle package relative to the module. Default: `tokibundle`. |

> [!WARNING]
> The editor has no authentication: anyone who reaches `addr` can change your catalogs. Serve it on a loopback address, as `127.0.0.1:8080`. It answers only requests for an IP address, `localhost` or the host of `addr`, to block DNS rebinding.

## repair

`toki repair` rewrites the messages of the default locale that disagree with their TIK from the TIK and regenerates the bundle. It doesn't add missing messages, which is what `toki generate` does.

| Flag | What it does |
| --- | --- |
| `-b path` | The path to the bundle package relative to the module. Default: `tokibundle`. |

## version

`toki version`, or `toki --version`, prints the version of Toki and the version and platform of Go it was built with. It adds the commit and its date when the build records them, as release builds and builds in a Git checkout do.

| Flag | What it does |
| --- | --- |
| `-full` | Also prints the build information with the module dependencies. |

## Language

Toki prints its usage, its log messages and its errors in American or British English, German, French, Italian, Russian or Ukrainian, following the locale of the terminal as GNU gettext does: the first of `LC_ALL`, `LC_MESSAGES` and `LANG` that is set, preceded by the languages that `LANGUAGE` lists. The locale `C` and the languages that Toki has no translation for get English. `-json` output is always English.

```sh
LANG=de_DE.UTF-8 toki help
```

The editor shows the language you pick in its settings, else the one your browser prefers.

## Color

In a terminal Toki colors its output, unless [`NO_COLOR`](https://no-color.org) is set or `TERM` is `dumb`. [`FORCE_COLOR`](https://force-color.org) colors it anywhere, as in CI logs. `-json` output isn't colored.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | Success, also for a help request. |
| `1` | The command failed. |
| `2` | Invalid arguments or an unknown command. |

# CLI

```
toki <command> [flags]
```

| Command | What it does |
| --- | --- |
| [`generate`](#generate-and-lint) | Extracts texts from the source code and generates the localization bundle. |
| [`lint`](#generate-and-lint) | Checks the source code and the catalogs without writing any files. |
| [`list`](#list) | Lists the messages of the catalogs, by default those to translate. |
| [`edit`](#edit) | Opens the translation editor. |
| [`repair`](#repair) | Rewrites native-locale messages that disagree with their TIK. |
| [`version`](#version) | Prints version information. |
| `help` | Prints the usage of a command. |

`toki help` lists the commands. `toki help <command>` and `toki <command> -h` print the usage of a command.

## generate and lint

`toki generate` scans the Go module for TIKs, adds new messages to the catalogs, removes the messages that the source code no longer uses and generates the [bundle package](../2-guide/2-bundle-files.md). `toki lint` runs the same checks without writing any files.

| Flag | What it does |
| --- | --- |
| `-l locale` | The default locale of the texts in the source code, in non-und BCP 47. Required when the bundle doesn't exist yet. Once it exists, it must match the default locale of the bundle. |
| `-t locale` | A translation locale in non-und BCP 47. Creates a catalog for the locale if none exists. Repeat it for more locales. `lint` ignores it. |
| `-m path` | The path to the Go module. Default: `.`. |
| `-b path` | The path to the bundle package relative to the module. Default: `tokibundle`. |
| `-require-complete` | Fails if a catalog has blank messages or messages that lack plural or select options. |
| `-ai-skills` | Writes the [skills for AI coding agents](../2-guide/3-ai-agents.md). Default: `true`. Turn it off with `-ai-skills=false`. `lint` ignores it. |
| `-json` | Prints the result as JSON to stdout, and the logs as JSON to stderr. |
| `-q` | Logs only errors. |
| `-v` | Logs more details, among them the options that each message lacks. |
| `-trimpath` | Logs the positions of TIKs relative to the module. Default: `true`. Turn it off with `-trimpath=false`. |

Every TIK in the module goes into the bundle package that `-b` names. Each main package that uses TIKs, in its own files or through the packages it imports, must import the bundle package, whose import registers its catalogs. Tests may leave it out. When `toki generate` creates the bundle package, it adds the import to the file that declares `func main` in each main package.

Toki scans the packages that the current build configuration includes. TIKs in files that build constraints leave out, as a file with `//go:build windows` on macOS, stay unseen, and `toki generate` removes their messages. `GOOS`, `GOARCH` and `GOFLAGS=-tags=…` change what Toki scans.

## list

`toki list` lists the messages of the catalogs. Without flags, it lists the first 50 messages that translators still have to write, blank ones and those that lack plural or select options, in every catalog and domain. It sorts them by locale, then by the first call with each TIK. The flags change each of these. Run it in the root of the module. It fails with "bundle is out of date" until `toki generate` has added the TIKs of the source code to the catalogs.

| Flag | What it does |
| --- | --- |
| `-locale locales` | Lists only the messages of the catalogs of these comma-separated locales, as `de,fr`. |
| `-domain names` | Lists only the messages of the TIKs of these comma-separated domains. A domain is named after itself and its parents, as `toki.cli` for the domain `cli` in the domain `toki`. A name selects only its domain, and `toki.*` selects `toki` and all its subdomains. |
| `-path paths` | Lists only the messages of the TIKs called in these comma-separated files and directories, relative to the module, as `internal/cli`, or absolute. A TIK called in several places needs only one of them in a path. A path that doesn't exist or lies outside the module is an error. |
| `-status statuses` | Lists only the messages with these comma-separated statuses: `blank`, `incomplete` or `complete`. Default: `blank,incomplete`. |
| `-match regexp` | Lists only the messages whose source message or translation matches the [regular expression](https://pkg.go.dev/regexp/syntax). `(?i)` ignores case. |
| `-sort keys` | Sorts the messages by these comma-separated keys: `locale`, `position` (of the first call with the TIK), `id`, `domain` or `status` (`blank`, then `incomplete`, then `complete`). A `-` before a key reverses its order, as `-status`. Ties keep the order of `locale`, then `position`. Default: `locale,position`. |
| `-offset n` | Leaves out the first `n` messages in the sort order. |
| `-limit n` | Lists at most `n` messages after those that `-offset` leaves out. `0` lists all. Default: `50`. |
| `-format format` | Prints each message in the format instead. See [Format](#format). |
| `-summary` | Prints the number of blank, incomplete and complete messages of each locale instead of the messages. `-summary=domain` prints them for each domain and locale. See [Summary](#summary). |
| `-json` | Prints the list as JSON. `-json=fields` prints only these comma-separated fields of the messages. See [JSON](#json). |
| `-b path` | The path to the bundle package relative to the current folder. Default: `tokibundle`. |

For each message, it prints a line with the status, locale, ID and position of the first call with the TIK. Indented lines follow with the message and, for an incomplete one, the options it lacks. The last line gives the number of messages:

```
BLANK ru msgbe2fefc496f64dfb cmd/app/copy.go:42:15:
  "{var0, plural, one {# file} other {# files}} copied."
INCOMPLETE ru msg4a7f2c9e81d05b36 cmd/app/lines.go:7:9:
  "{var0, plural, one {# строка} other {# строки}}"
  missing options "few", "many"
2 messages to translate
```

When `-offset` or `-limit` leave out messages, the last line counts those it lists, as `50 of 312 messages to translate`, and a line after it gives the `-offset` that lists the next ones, as `-offset 50 lists the next messages`.

A blank message shows its source message, the others their translation. This finds every translation of a text:

```sh
toki list -status complete,incomplete -match '(?i)copied'
```

In a terminal it colors the lines, unless the environment variable [`NO_COLOR`](https://no-color.org) is set or `TERM` is `dumb`. [`FORCE_COLOR`](https://force-color.org) colors them anywhere, as in the log of a CI job. `NO_COLOR` wins over `FORCE_COLOR`.

### Format

`-format` prints each message on a line of text and fields, which it writes in braces:

```sh
toki list -locale de -format '{status} {id} | {file}:{line}  {text}'
```

```
blank msgbe2fefc496f64dfb | cmd/app/copy.go:42  {var0, plural, one {# file} other {# files}} copied.
incomplete msg4a7f2c9e81d05b36 | cmd/app/lines.go:7  {var0, plural, one {# Zeile} other {# Zeilen}}
```

| Field | What it holds |
| --- | --- |
| `{status}`, `{locale}`, `{id}`, `{message}`, `{source}`, `{description}`, `{context}`, `{domain}` | The fields of `-json` of the same names. `{status}` is `blank`, `incomplete` or `complete` in any language. |
| `{missing}`, `{positions}`, `{plural-options}`, `{selectordinal-options}` | The lists of `-json` of the same names, separated by `, `. |
| `{position}` | The first call with the TIK, as `file:line:column`. |
| `{file}`, `{line}`, `{column}` | The parts of `{position}`. |
| `{text}` | The message, or the source message of a blank message, as the default lines show it. |

`:q` after the name of a field quotes it with Go's escapes, as `{text:q}` and the default lines do. A message of several lines then stays on the line of its message.

It prints the other fields as they are. In a terminal, `{status}`, `{locale}`, `{id}`, `{missing}` and the position fields keep the colors of the default lines, and the text of the format stays plain. The same environment variables turn the colors on and off. It prints the number of messages and the hint for `-offset` to stderr, which leaves stdout to the messages for other programs. A `{` without a `}` after it is text. A field that `toki list` doesn't have is an error, and so is `-format` with `-json`.

### Summary

`-summary` counts the messages that `-locale`, `-domain` and `-match` select, by locale and status, instead of listing them:

```sh
toki list -summary -domain toki.cli
```

```
LOCALE  BLANK  INCOMPLETE  COMPLETE  PROGRESS
de          3           0        85       96%
en          0           2        86       97%
ru          2           1        85       96%
Total       5           3       256       96%
```

`PROGRESS` is the share of complete messages, rounded down: it reaches 100% only when every message is complete. A locale without messages that the flags select shows `–`. The `Total` row adds up the locales when there are several. `-summary` counts every status, which leaves no work for `-status`, `-sort`, `-offset`, `-limit` and `-format`: they are errors with `-summary`. With `-json`, it prints the counts:

```json
{
  "blank": 5, "incomplete": 3, "complete": 256,
  "locales": [
    {"locale": "de", "blank": 3, "incomplete": 0, "complete": 85},
    {"locale": "en", "blank": 0, "incomplete": 2, "complete": 86},
    {"locale": "ru", "blank": 2, "incomplete": 1, "complete": 85}
  ]
}
```

`-summary=domain` counts the messages of each domain separately. It gives each domain that the flags select a row for each locale:

```sh
toki list -summary=domain -locale de,fr -domain 'toki.*'
```

```
DOMAIN       LOCALE  BLANK  INCOMPLETE  COMPLETE  PROGRESS
toki.cli     de          0           0        94      100%
toki.cli     fr          0           0        94      100%
toki.editor  de          0           3       194       98%
toki.editor  fr          5           0       192       97%
Total                    5           3       574       98%
```

With `-json`, each entry of `locales` also has the `domain` of its counts.

### JSON

With `-json`, it prints the list for AI agents and other programs:

```sh
toki list -json -locale ru -limit 2
```

```json
{
  "total": 37,
  "domains": {"toki.cli": "The output of toki, the command-line tool that Go developers run …"},
  "messages": [
    {
      "locale": "ru",
      "id": "msgbe2fefc496f64dfb",
      "status": "blank",
      "source": "{var0, plural, one {# file} other {# files}} copied.",
      "description": "Status line after a copy finishes.",
      "domain": "toki.cli",
      "positions": ["cmd/app/copy.go:42:15"],
      "plural-options": ["one", "few", "many", "other"]
    },
    {
      "locale": "ru",
      "id": "msg4a7f2c9e81d05b36",
      "status": "incomplete",
      "message": "{var0, plural, one {# строка} other {# строки}}",
      "missing": ["few", "many"],
      "source": "{var0, plural, one {# line} other {# lines}}",
      "domain": "toki.cli",
      "positions": ["cmd/app/lines.go:7:9"]
    }
  ]
}
```

| Field | What it holds |
| --- | --- |
| `total` | The number of messages that the flags select, including those that `-offset` and `-limit` leave out. |
| `domains` | The description of each domain of the listed messages that has one. |
| `locale`, `id` | The catalog and the ID of the message. |
| `status` | `blank` for a message without text, `incomplete` for one that lacks plural or select options, `complete` for any other. |
| `message` | The text of a message that isn't blank. |
| `missing` | The options that an incomplete message lacks. |
| `source` | The message in the catalog of the default locale. |
| `description`, `context` | The comment above the TIK and the context of the TIK. |
| `domain` | The domain of the TIK. |
| `positions` | The calls with the TIK, as `file:line:column` relative to the module. |
| `plural-options`, `selectordinal-options` | The options that a blank message needs in its locale for its `plural` and `selectordinal` arguments. |

`-json=fields` prints only these comma-separated fields of the messages, and `domains` only with `domain`. Like any field, a selected one is left out where it's empty:

```sh
toki list -json=id,source -locale ru -limit 2
```

```json
{
  "total": 37,
  "messages": [
    {"id": "msgbe2fefc496f64dfb", "source": "{var0, plural, one {# file} other {# files}} copied."},
    {"id": "msg4a7f2c9e81d05b36", "source": "{var0, plural, one {# line} other {# lines}}"}
  ]
}
```

`toki list` succeeds whatever it lists. `toki lint -require-complete` fails while a catalog is incomplete.

## edit

`toki edit` opens the translation editor. It lists the TIKs of the module with their messages in every catalog, validates ICU messages while you type, writes the edits to the catalogs and regenerates the bundle. Run it in the root of the module, after `toki generate` created the bundle.

| Flag | What it does |
| --- | --- |
| `-server addr` | Serves the editor over HTTP on `addr` instead of opening the desktop app. |
| `-b path` | The path to the bundle package relative to the current folder. Default: `tokibundle`. |

The desktop app needs a toki built with cgo, which `go install` and `go run` use where a C compiler is available. Builds without cgo, such as the release binaries for Linux and Windows, need `-server`.

> [!WARNING]
> The editor has no authentication: anyone who reaches `addr` can change your catalogs. Serve it on a loopback address, as `127.0.0.1:8080`.

> [!TIP]
> The editor caches the scan of the module in `.toki/index.db`, together with the edits not yet written to the catalogs. Add `.toki/` to `.gitignore`.

## repair

`toki repair` rewrites the native-locale messages that disagree with their TIK from the TIK and regenerates the bundle. It doesn't add missing messages, which is what `toki generate` does. Run it in the root of the module.

| Flag | What it does |
| --- | --- |
| `-b path` | The path to the bundle package relative to the current folder. Default: `tokibundle`. |

## version

`toki version`, or `toki --version`, prints the version of Toki and the version and platform of Go it was built with. It adds the commit and its date when the build records them, as release builds and builds in a Git checkout do.

| Flag | What it does |
| --- | --- |
| `-full` | Also prints the build information with the module dependencies. |

## Language

Toki prints its usage, its log messages and its errors in English, German, French, Russian or Ukrainian, following the locale of the terminal as GNU gettext does: the first of `LC_ALL`, `LC_MESSAGES` and `LANG` that is set, preceded by the languages that `LANGUAGE` lists. The locale `C` and the languages that Toki has no translation for get English. `-json` output is always English.

```sh
LANG=de_DE.UTF-8 toki help
```

The editor that `toki edit` opens shows the language you pick in its settings. Until you pick one, the desktop app follows the terminal, and `-server` follows the language the browser prefers.

## Exit codes

| Code | Meaning |
| --- | --- |
| `0` | Success, also for a help request. |
| `1` | The command failed. |
| `2` | Invalid arguments or an unknown command. |

# Changelog

This file records the notable changes of each release in the format of
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/). The release
workflow publishes the section of a version as its GitHub release notes.
Releases up to v0.8.5 have their notes on
[GitHub Releases](https://github.com/romshark/toki/releases) only.

## [Unreleased]

### Added

#### All commands

- Print the usage, the flags, the log messages and the errors in American or British English, German, French, Italian, Russian or Ukrainian, as the locale of the terminal sets: `LANGUAGE`, then the first of `LC_ALL`, `LC_MESSAGES` and `LANG`. The locale `C` and other languages get English. `-json` output stays English, as do the details that Go, the file system and the source scan add to an error.
- Include the licenses of the dependencies in the release archives, in `THIRD_PARTY_LICENSES.txt`.

#### `toki generate` and `toki lint`

- Report a main package that uses TIKs without importing the bundle package, each in its own files or through the packages it imports: "package main uses TIKs but doesn't import the bundle package". Tests may leave it out.
- Keep the translations of a changed TIK as outdated instead of deleting them, when the old and the new TIK have equal or similar text, as after a typo fix or a move into another domain. The bundle treats an outdated message as blank until `toki apply` or `toki edit` confirms or replaces its translation. `toki list` lists it with the source message of the old TIK.
- Warn about each removed TIK that takes translations along, with the locales that lose one: "removed TIK: its translations are deleted". `toki lint` previews them without deleting anything, and `-json` lists every removed TIK in `removed`.

#### `toki init`

- Add `toki init`, which creates the bundle package, the domain file and the import of the bundle package in each main package. It leaves an existing bundle as it is.
- Write skills for AI coding agents to `.claude/skills/` and `.agents/skills/` in the module: `toki` for writing TIKs and `toki-translate` for translating the catalogs. Toki owns these files and rewrites them on every run whenever they differ from what it writes. Rerun `toki init` after upgrading Toki to update them. `-ai-skills=false` turns this off.

#### `toki add`

- Add `toki add`, which adds blank catalogs for locales to the bundle, as `toki add de fr`.

#### `toki edit`

- Add `toki edit`, a translation editor that replaces `toki webedit`. It lists the TIKs of the module with their messages in every catalog, filters them by status, locale and domain, searches them and shows where the source code uses each TIK. It validates ICU messages and their arguments while you type and keeps edits as drafts until you apply them, one or all at once, which regenerates the bundle. When the bundle is out of date or corrupt, it offers to run `toki generate` or `toki repair`.
- Open the editor in the browser. `-http <address>` sets the address it serves on, and `-b` the bundle package path.
- Install toki on macOS with Homebrew: `brew install --cask romshark/tools/toki`.
- Reorder the locales by dragging them in the sidebar. Every page shows them in that order, which the browser remembers. Until then, the default locale comes first.
- Open the search of the messages with ⌘K on macOS and Ctrl+K elsewhere, and close it with Escape. The search field shows the shortcut, except on touch screens.
- Collapse the Domains, Locales and Filter sections of the sidebar, and the ICU Messages and Source Occurrences sections on the page of a TIK. The browser remembers which ones you closed.
- Drag the right edge of the sidebar to resize it between 15rem and 32rem. The browser remembers the width.
- Pick the motion of the editor in the settings: Animated, Reduced Motion, or System, which follows the reduced motion setting of the OS.
- Pick the contrast of the editor in the settings: Standard, High Contrast, or System, which follows the contrast setting of the OS. High contrast shows dimmed text at full strength and draws borders as strong as the text.
- Show the version of the editor in the settings, with a button that copies it for a bug report, and the licenses of the software it includes, with their texts.
- Show the editor in American or British English, German, French, Italian, Russian or Ukrainian: the language you pick in the settings, else the language the browser prefers.
- Show the source message and the translation of the old TIK under an outdated message, which Use Previous Translation makes its translation again. The Outdated filter and the dashboard count the TIKs with outdated messages.

#### `toki repair`

- Add `toki repair`, which rewrites the messages of the default locale that disagree with their TIK from the TIK and regenerates the bundle. `-b` sets the bundle package path.

#### `toki list`

- Add `toki list`, which lists the messages left to translate with the positions of their TIKs, as text, JSON grouped by TIK or a summary per locale. It also lists the invalid messages on which `toki generate` fails.

#### `toki apply`

- Add `toki apply`, which checks translations, given as JSON that maps message IDs to the translations of each locale, and writes those that pass into the catalogs. It gives the reason for each message it rejects, as a missing plural option or an argument the source message lacks. It leaves drafts for their authors to apply or discard, and `-drafts` applies them.

#### `toki draft`

- Add `toki draft`, which runs the checks of `toki apply` but saves translations as drafts for review instead of putting them in the bundle. The `toki-translate` skill has AI agents draft by default and apply only when asked.

#### `toki help`

- Add `toki help`, which lists the commands, and `toki help <command>`, which describes a command and its flags. `toki -h` and `toki --help` print the list too. `toki` without a command prints it to stderr and exits with code 2.

#### `toki version`

- Accept `toki --version` and `toki -version`.

### Changed

#### All commands

- Move the command to `github.com/romshark/toki/cmd/toki`, which makes `github.com/romshark/toki` the package that reads the texts. Install it with `go install github.com/romshark/toki/cmd/toki@latest`, or run it with `go run github.com/romshark/toki/cmd/toki@latest`.
- Run in any directory of the module: toki finds it by the nearest `go.mod` up from the current directory, and `-b` is relative to it. A `//go:generate toki generate` directive works in any package.
- Pack the Windows binaries of a release in `.zip` archives, which Explorer opens, instead of `.tar.gz`.

#### `toki generate` and `toki lint`

- Find the TIKs passed to `String` and `Write` of `toki.Reader` instead of the `Reader` of the bundle package.
- Scan the module faster, as do `toki repair` and `toki edit`.
- Take about 95% less time on large bundles, as do `toki repair` and `toki edit`.
- Skip compiling the bundle package, which took 41 s of the first run after a change of the bundle with 10,000 TIKs in 12 locales. `toki repair` and `toki edit` skip it too.
- Write only the files that change.
- Fail with "bundle contains corrupt messages of the default locale: run `toki repair`" when a message of the default locale disagrees with its TIK, instead of generating the bundle from it. A message disagrees when its TIK fully determines it but the catalog has another text, or when its placeholder metadata doesn't match the TIK. To change such a message, change its TIK in the source code.
- Fill an empty message of the default locale from its TIK instead of keeping it empty.
- Write `{name}` as `{var0_gender, select, other {{var0}}}` instead of `{var0}` into the catalog of the default locale, which shows translators that they can select on the gender. The message of the default locale may select on it too, as Russian "Анна получила" and "Иван получил" need. A translation may still use `{var0}` alone.
- Write `{currency}` as `{var0, number, currency}` instead of `{var0, number, ::currency/auto}`, which isn't valid ICU. `toki generate` updates existing translations and drafts.
- Count blank messages as incomplete. `-require-complete` fails on catalogs with untranslated messages, and the completeness report counts them. A blank message used to count as complete once its catalog was written.
- Print the `-json` result to stdout instead of stderr, on one line unless stdout is a terminal.
- Rename `col` of the source errors in the `-json` result to `column`, which matches `{column}` of `toki list -format`. Drop `error` from the result: read the error from the JSON log on stderr, like with `toki list` and `toki apply`. An error that stops the scan prints no result.
- Log only problems and the changes that `toki generate` makes, without the summary it ended with. `-stat` prints the summary, as does a failing `-require-complete`. `toki list -summary` gives the completeness of each catalog.
- Reject `-q` together with `-v` or `-stat`.
- Give positions relative to the module, like `cmd/app/net.go:18:9`, in the logs and in `-json`. They started with a `/`, and those of source errors were absolute.
- Print the usage for `-h` to stdout, headed by the name of the command and what it does instead of "Usage of toki:". Report an unknown flag in one line, without the usage.
- Check plural options against the plural rules of CLDR 49 instead of CLDR 47. A message that lacks an option its locale now has counts as incomplete: the ordinal `few` in Afrikaans, the ordinals `one`, `two` and `few` in Bulgarian, the ordinal `one` in Spanish, the cardinal `many` in Galician and the cardinal `one` in Vietnamese. Plural messages in Chuvash, Interlingue, Konkani, Samogitian and Tajik, which allowed only `other`, now need the options of their plural rules.

#### Generated bundle

Run `toki generate` to apply these.

- Move the API of the bundle package to package `github.com/romshark/toki`. Importing the bundle package makes its catalogs available to package `toki`. To migrate:
  1. Run `toki generate`, then `go mod tidy`, which adds `github.com/romshark/toki` to `go.mod`.
  2. Replace `Reader`, `Match`, `Default`, `Locales`, `Readers`, `String`, `Gender`, `GenderNeutral`, `GenderMale`, `GenderFemale`, `Currency`, `MissingTranslation` and `BufferCap` of the bundle package with those of package `toki`. `Locales` and `Readers` return iterators instead of slices. `slices.Collect` makes a slice of one.
  3. Import the bundle package for its side effect, as `import _ "example.com/app/tokibundle"`, in each main package and in each test that renders texts. Other packages import only `toki`.
- Remove `Catalogs`. Use `toki.Readers`.
- Remove `ForBase`, which found only a catalog of the bare language, as `pt`, and missed `pt-BR`. Use `toki.Match`.
- Start each generated `.go` file with `// Code generated by github.com/romshark/toki. DO NOT EDIT.` instead of `// Generated by …`. Go tools such as gopls and golangci-lint recognize only this form as generated code.
- Identify locales with `locale.Tag` of `github.com/romshark/cldr/locale` instead of `language.Tag` of `golang.org/x/text/language`, in `toki.Match`, `toki.Locales`, `Reader.Locale` and `toki.MissingTranslation`. `toki.Match` returns a `locale.Confidence`. `toki.Currency` takes a `currency.Code` of `github.com/romshark/cldr/currency` instead of a `currency.Type` of `github.com/go-playground/locales/currency`. To migrate:
  1. Run `toki generate`, then `go mod tidy`.
  2. Replace `language.Parse` and `language.MustParse` with `locale.Parse` and `locale.MustParse`, and tags such as `language.German` with `locale.MustParse("de")`. `locale.ParseAcceptLanguage` returns only the tags.
  3. Replace the currencies of `github.com/go-playground/locales/currency` with those of `github.com/romshark/cldr/currency`, such as `currency.EUR`.
- Write the numbers of `{integer}`, `{number}` and `#` in the decimal format of the locale instead of as Go formats them, such as `1,234.5` in English and `1.234,5` in German. `{number}` rounds to 3 fraction digits, as `3.142` for 3.1415912. A plural picks its option by its number as written.
- Write `{ordinal}` by the rules of CLDR, such as `2nd` in English, `2.` in German and `第2` in Japanese. Its message had the English suffix in every locale, as `{var0, selectordinal, other {#th}}`, and rendered "2th" until someone completed it. It's now `{var0, ordinal}`, which needs no plural options. `toki generate` replaces the English suffix in existing messages, translations and drafts. To write an ordinal for another gender or case, as the feminine `1re` in French, use `selectordinal`, which existing messages keep. A float rounds to an integer.
- Write dates, times and currency amounts by the data of CLDR 49 instead of CLDR 36, such as `10:11 AM` instead of `10:11 am` in English. A currency amount has the fraction digits of its currency, such as `¥1,234` instead of `¥1,234.00`.
- Return the reader of the default locale from `toki.Match` when no locale matches, instead of the reader of the first catalog.
- Render a blank message with the message of the nearest parent locale by CLDR that has one, as `en` for `en-GB` or `es` for `es-MX`, by the plural rules and formats of its own locale, before the default locale. With German as the default locale, a blank message of `en-GB` rendered in German even with a catalog of `en`.

#### `toki version`

- Print the Go version and platform instead of the build information with every dependency. `-full` adds the build information.

#### Requirements

- Require Go 1.27.5.
- Depend on `github.com/romshark/cldr` instead of `golang.org/x/text` and `github.com/go-playground/locales`.

### Removed

#### `toki generate` and `toki lint`

- Remove the support for several bundle packages in 1 module. Every TIK of the module goes into the bundle package that `-b` names. Merge the bundle packages of a module into 1.
- Remove `-l` and `-t`. Create the bundle with `toki init -l en` and add catalogs with `toki add de fr`. Without a bundle, both commands fail with "bundle not found".
- Remove `-m`. Run toki in the module instead, as `cd path/to/module && toki generate`.
- Remove `-trimpath`. Positions are always relative to the module.

#### Generated bundle

Run `toki generate` to apply these.

- Remove `Reader.Translator`, which returned the translator of `github.com/go-playground/locales`. Format with the packages of `github.com/romshark/cldr` in the locale of the reader instead, such as `number.Decimal(reader.Locale())`.

#### `toki webedit`

- Remove `toki webedit`. Use `toki edit`.

### Fixed

#### All commands

- Ignore the domain files of the directories that `./...` skips: nested modules, `testdata`, `vendor` and names starting with `.` or `_`. `toki edit` listed their domains, and an invalid one stopped every command.
- Fail on an argument that the command doesn't take, as `./...`, instead of ignoring it and every flag after it. `toki lint ./... -require-complete` passed without checking the catalogs.
- Color the log messages when stderr is a terminal or `FORCE_COLOR` is set. They followed stdout and ignored `FORCE_COLOR`: `toki generate 2>log.txt` wrote color codes into the file.

#### `toki generate` and `toki lint`

- Fail `toki lint` on a new or changed TIK that `toki generate` hasn't added to the bundle yet, and on a blank message of the default locale. It passed, and the bundle panicked on the TIK at runtime.
- Reject a message that adds or leaves out an argument of its TIK, or changes its type or style, and log its locale and ID. The bundle panicked on such a message, as on `{var5}` in a message of a TIK with one placeholder, or rendered it wrong. `toki generate` still updates the catalogs, where `toki apply` can fix the message, but not the Go bundle.
- Find the bundle package on Windows instead of emptying its catalogs, and stop taking other packages whose path ends in the bundle's name for it.
- Reject a TIK used in multiple domains instead of writing a bundle that doesn't compile and breaks every later run.
- Give a TIK in a cgo file the domain of its directory. It had no domain, and the same TIK in another file of that domain made the bundle fail to compile.
- Judge `-require-complete` and the completeness report by the catalogs after adding new TIKs and removing deleted ones. A removed incomplete message kept failing the check, and a new blank one passed it.
- Stop panicking when the TIK removed from the source was the last one.
- Give the position of a TIK with a plural that is never closed, such as `{# messages from {text}`. It failed with "unexpected EOF".
- Delete a message of a removed TIK that the catalog of the default locale lacks, as after a merge. It stayed in the other catalogs and made the bundle fail to compile with a duplicate key in a map literal.
- Keep the existing Go files of the bundle when generating them fails. A formatting error left an empty `bundle_gen.go`.
- Delete the generated Go file of a catalog whose `.arb` file was deleted. It stayed in the bundle package.
- Reject a catalog whose file name isn't the one Toki writes for its locale, like `catalog_pt-BR.arb` for `catalog_pt_br.arb`. Toki created a second catalog with that name, and `toki generate` deleted the translations added to it.
- Stop deleting generated files in the subfolders of the bundle package when the version of Toki changes.
- Write the version of Toki into generated files as `v1.2.3` from release binaries and Homebrew too, instead of `1.2.3`. Mixed with `go install` builds, each run rewrote every generated file and catalog.
- Return the error when writing a catalog fails partway instead of reporting success for a truncated `.arb` file.
- Stop panicking with `-json` on errors that stop the source scan.
- Count every use of a TIK in `tiks` of `-json` and `tiks.total` of `-stat`. They counted each TIK once and always equaled `tiks-unique`.
- Reject arguments passed as a slice literal with keys, as `[]any{0: n}...`, with "can't unpack composite literal" instead of panicking.
- Accept an alias of `time.Time`, as `type T = time.Time`, for a date or time placeholder. It failed with "arg 0 must be time.Time".
- Update the descriptions in the catalogs when the comments above a TIK change. They kept the comment from when the TIK was added, and only the one above its first call.
- Take a description only from a comment that starts the line above a TIK, without `/* */` and directives such as `//nolint:`. The trailing comment of the line above became the description of the TIK below.
- Name an invalid select option in the report of `-v`, as "neutral". It showed the option with its message.
- Log the locale and ID of a message with a syntax error or a plural or select option that isn't allowed, as `few` in German. It stopped every command with an error that didn't name the message.
- Write the placeholder metadata of a message to every catalog, with a type for `{integer}` and `{number}`. Translated catalogs left it out for messages added after their creation, which editors such as ARB Editor for VS Code flag as undefined placeholders.
- Quote the escaped braces of a TIK in its message, and a `#` in the text of a pluralization, as in `Use \{curly\} braces` and `{# issues tagged #bug}`. `toki generate` panicked with "unsupported argument name", `\}` failed with an ICU syntax error or ended a pluralization, and the plural rendered "3 issues tagged 3bug". If `toki generate` then reports the bundle as corrupt, run `toki repair`. Quote a `#` as `'#'` in the plural options you wrote.

#### Generated bundle

Run `toki generate` to apply these.

- Render placeholders numbered 10 and above with their own argument. `{var10}` rendered argument 1.
- Pick the option of a `selectordinal` by the ordinal plural rules. English rendered 2 as "2th" instead of "2nd".
- Support exact `=n` plural options and plural offsets. `=n` options were ignored, and the plural category didn't subtract the offset.
- Render `#` as a negative number when the offset of a plural is larger than its unsigned argument. `uint(0)` with `offset:1` rendered 18446744073709551615 instead of -1.
- Unescape apostrophes in catalog messages like ICU does. "He's here" rendered as "Hes here".
- Generate valid Go for TIKs that contain a backtick. Generation failed with a formatting error.
- Render a translation that selects on the gender of a `{name}`, as `{var0_gender, select, ...}`, or on its value. The bundle panicked with "interface conversion: interface {} is tokibundle.String, not string".
- Generate a `{number}` followed by text, by another placeholder or by the end of an option, as in `{number} items`. `toki generate` panicked with "unsupported number style".
- Pick the plural option of a number with a fraction by its fraction digits. English rendered 1.5 as "1.5 file" instead of "1.5 files".
- Render the arguments of named types, such as `type Count int`, and of `uintptr`. `{integer}` and `{number}` rendered nothing, and a plural took the option `other` and ignored its `=n` options and its offset.
- Generate a bundle with a catalog of a locale that `github.com/go-playground/locales` lacks, such as `hi-Latn`. The bundle didn't compile.
- Render the text after a `select` or a `plural` nested in a plural option once. The bundle rendered it twice, first with `#` as it is: `{n, plural, other {{g, select, male {his} other {their}} # files}}` rendered "his # files 2 files" instead of "his 2 files".

#### `toki version`

- Print `Toki (devel)` instead of `Toki v(devel)` for `go run` in a local checkout.

[Unreleased]: https://github.com/romshark/toki/compare/v0.8.5...HEAD

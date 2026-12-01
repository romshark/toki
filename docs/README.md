---
name: Toki
repository: https://github.com/romshark/toki
address: https://romshark.github.io/toki/
suggested: true
---

# Introduction

Toki is an i18n framework built on Textual Internationalization Keys ([TIK](https://github.com/romshark/tik)): the text in the source code is the key of its translations.

`toki generate` finds the TIKs in the source code, checks how the code uses them and keeps the catalogs up to date: [app resource bundle (.arb)](https://github.com/google/app-resource-bundle) files of [ICU messages](https://unicode-org.github.io/icu/userguide/format_parse/messages/). It compiles the catalogs into a bundle for each programming language of the project.

Toki supports Go out of the box and other languages through [plugins](3-plugins/1-introduction.md), such as [TypeScript](3-plugins/2-typescript.md). All languages share the same catalogs, which gives a text one translation wherever the code uses it.

`toki edit` opens an editor for translating the catalogs.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="img/editor-dark.webp">
  <img src="img/editor-light.webp" alt="The messages page of the Toki editor: the English, Ukrainian and Japanese messages of each TIK side by side, with the domains, locales and filters in the sidebar">
</picture>

## A new, better way to internationalize

Traditional key-based i18n refers to each text by an abstract key, and keeps the text in a file away from the code:

```go
i18n.ByKey("dashboard.report.summary", numberOfMessages, dateTime)
```

With TIK and Toki, the text in the code ***is*** the key, in Go:

```go
reader.String(`You had {# messages} at {time-short}.`, numberOfMessages, dateTime)
```

And in TypeScript:

```ts
tr.t("You had {# messages} at {time-short}.", numberOfMessages, dateTime);
```

- **Readable code**: anyone reading the code, AI agents included, sees exactly what users will read, with no keys to look up or name.
- **More context for translators**: the comment above a call goes into the catalog as the description of its message. A [context](https://github.com/romshark/tik/blob/main/SPECIFICATION.md#context), as in `[verb] Book`, tells apart texts that read the same but translate differently.

  ```go
  // Status of a meeting room that nobody booked for the selected time.
  reader.String(`Free`)
  ```

  Without the comment, a translator might read `Free` as "at no cost" and write German "Kostenlos" instead of "Frei".
- **Generated messages**: Toki writes the ICU message of the default language from the TIK, with its plurals, dates and times. You add only the plural forms that a TIK can't express, as English `one`.
- **Mistakes caught before production**: `toki generate` and `toki lint` check every call, locally and in CI/CD. They report a missing or extra argument, an argument of the wrong type, and a plural or select option that a language doesn't have. With `-require-complete`, CI fails on messages that aren't fully translated.
- **Compiled catalogs**: Toki compiles every message into a function that writes its text and arguments. Rendering a message takes a lookup and a function call, with no ICU messages to parse or interpret on each call. In Go, `Write` streams into any `io.Writer`, `String` renders into a pooled buffer, and the translations ship inside your binary, with no files to deploy or keep in sync.

## Next steps

[Install toki](1-get-started/1-installation.md), follow the [quick start](1-get-started/2-quick-start.md) to internationalize a Go program, then [add languages](1-get-started/3-add-languages.md) to it. To localize TypeScript as well, set up the [TypeScript plugin](3-plugins/2-typescript.md).

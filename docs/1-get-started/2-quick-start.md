---
suggested: true
---

# Quick start

This guide internationalizes a small Go program. To start with a Go module of your own, skip to [Generate a bundle](#generate-a-bundle) and run the commands in the root of your module. To localize TypeScript, generate the bundle the same way, then set up the [TypeScript plugin](../3-plugins/2-typescript.md).

You need Go 1.27.4 or later. On Linux, check the [requirements of the desktop editor](1-installation.md#the-desktop-editor) first.

## The example program

Create a module with a program that prints a message:

```sh
mkdir tokiexample && cd tokiexample
go mod init tokiexample
```

```go title="main.go"
package main

import (
	"fmt"
	"time"
)

func main() {
	now, numMsgs := time.Now(), 42
	fmt.Printf(
		"It's %s and you have %d message(s)\n",
		now.Format("Monday, Jan 2, 2006"), numMsgs,
	)
}
```

## Generate a bundle

Generate a new Toki bundle package with the default language `en` (English):

```sh
go run github.com/romshark/toki/cmd/toki@latest generate -l en && go mod tidy
```

This creates the bundle package `tokibundle/`, the [domain](../2-guide/1-domains.md) file `.tokidomain.yml` and the [skills for AI coding agents](../2-guide/3-ai-agents.md) in `.claude/skills/` and `.agents/skills/`. It also adds the import of the bundle package to `main.go`.

## Write TIKs

Adjust the messages in your source code to TIKs. Use the [TIK cheatsheet](https://romshark.github.io/tik/cheatsheet/) for help and guidance. Package `github.com/romshark/toki` reads the localized texts.

The bundle package is `tokibundle` in the root of the module, imported here as `tokiexample/tokibundle`. Importing it makes its catalogs available to package `toki`. The main package imports it for this side effect alone, as `toki generate` set up, and other packages use only package `toki`. `toki generate` and `toki lint` report a main package that uses TIKs without importing the bundle package.

```go title="main.go"
package main

import (
	"fmt"
	"time"

	_ "tokiexample/tokibundle" // Registers the catalogs.

	"github.com/romshark/toki"
	"golang.org/x/text/language"
)

func main() {
	now, numMsgs := time.Now(), 42

	// Get a localized reader for British English.
	// Toki will automatically select the most appropriate translation catalog available.
	reader, _ := toki.Match(language.BritishEnglish)

	// This comment describes the text below and is included in the translator context.
	fmt.Println(reader.String(
		`It's {date-full} and you have {# messages}`,
		now, numMsgs,
	))
}
```

Regenerate the bundle to include the new localized message:

```sh
go run github.com/romshark/toki/cmd/toki@latest generate
```

This adds the new message to `tokibundle/catalog_en.arb`. Toki can't translate your messages fully: the message has only the `other` plural option, and the generator report shows that the translation for `en` is still incomplete.

```
"msgbe2fefc496f64dfb": "It''s {var0, date, full} and you have {var1, plural, other {# messages}}",
```

## Complete the translation

To complete the translation, add the missing `one {# message}` [plural option](https://cldr.unicode.org/index/cldr-spec/plural-rules) to the [ICU message](https://unicode-org.github.io/icu/userguide/format_parse/messages/) in `catalog_en.arb`:

```
"msgbe2fefc496f64dfb": "It''s {var0, date, full} and you have {var1, plural, one{# message} other {# messages}}",
```

You can also make it a bit better by adding a special case for `0`:

```
"msgbe2fefc496f64dfb": "It''s {var0, date, full} and you have {var1, plural, =0{no messages} one{# message} other {# messages}}",
```

> [!TIP]
> The double apostrophe `''` is not a typo. It's [ICU's escape for a single quote](https://unicode-org.github.io/icu/userguide/format_parse/messages/#quotingescaping).

> [!TIP]
> Use `toki edit` to open the native desktop editor for translations, or `toki edit -server <addr>` to run it as a plain HTTP server.

After editing the catalog files, rerun the generator to update your bundle:

```sh
go run github.com/romshark/toki/cmd/toki@latest generate
```

Next, [add languages](3-add-languages.md) to your program.

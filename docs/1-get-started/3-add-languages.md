# Add languages

Add the new locales to the bundle:

```sh
go run github.com/romshark/toki/cmd/toki@latest add en-US de fr
```

This creates 3 new catalogs: American English (`en-US`), German (`de`) and French (`fr`). Every message of a new catalog starts blank.

Provide your translators with the new `.arb` files, or translate the messages yourself in the `.arb` files or with `toki edit`. Once you have the translated `.arb` files, replace the ones in the bundle package and rerun the generator to update it:

```sh
go run github.com/romshark/toki/cmd/toki@latest generate
```

Toki rejects plural options that the locale of a catalog doesn't have, and reports how complete each catalog is. [`toki list`](../3-reference/1-cli.md#list) lists the messages left to translate, with the options that each one is missing.

To remove a language, delete its `.arb` file and run `toki generate`.

> [!TIP]
> If you write your TIKs in a language other than English, the [CLDR plural rules table](https://www.unicode.org/cldr/charts/49/supplemental/language_plural_rules.html) shows the plural options of each language.

Next, check your translations in [continuous integration](4-ci.md).

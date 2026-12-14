---
name: toki-translate
description: >-
  Translate the Toki catalogs of this module: fill in blank and incomplete ICU
  messages in the catalog_<locale>.arb files of {{.BundleDir}}, with the plural
  forms each language needs, and add languages. Use when asked to translate the
  app or add a language, or when toki reports a catalog below 100% completeness.
---

{{template "header"}}

# Translate Toki catalogs

Each locale has a catalog in `{{.BundleDir}}/`, named after the locale in lowercase with `_` in place of `-`, as `catalog_pt_br.arb` for `pt-BR`. `{{.NativeCatalog}}` holds the messages of the default locale `{{.DefaultLocale}}`, which Toki writes from the TIKs in the source code.

A catalog is a JSON file in the ARB format. It holds each message as an ICU message under its ID, and the metadata of the message under `@` and the ID. Read the catalogs with `toki list` and write translations with `toki apply`, not by hand.

## Run toki

{{template "run" .}}

## Find what to translate

A message with the value `""` is blank: readers of the catalog get the text in `{{.DefaultLocale}}` instead. A blank message whose TIK replaced a translated one is outdated: it keeps the translation of the old TIK for you to confirm. A message that lacks plural or select options is incomplete. `toki list` lists all 3, after `toki generate{{.Flags}}` added the new TIKs to the catalogs:

```sh
toki list{{.Flags}} -json -locale de -limit 20
```

```json
{
  "total": 37,
  "domains": {"app": "The web shop. Address the customer informally."},
  "messages": [
    {
      "locale": "de",
      "id": "msgbe2fefc496f64dfb",
      "status": "blank",
      "source": "{var0, plural, one {# file} other {# files}} copied.",
      "description": "Status line after a copy finishes.",
      "domain": "app",
      "positions": ["cmd/app/copy.go:42:15"],
      "plural-options": ["one", "other"]
    }
  ]
}
```

- `total` counts the messages to do, of which `-limit` lists the first. After applying their translations, run the same `toki list` again rather than `-offset`: translated messages leave the list. `-locale` and `-domain` narrow it, as `-locale de,fr`.
- `status` is `blank`, `outdated` or `incomplete`. An incomplete message has its value in `message` and the options it lacks in `missing`. An outdated message has the translation of the old TIK in `message` and the source message of the old TIK in `previous-source`.
- `source` is the message in `{{.DefaultLocale}}`, `description` the comments above the calls and `context` the context of the TIK.
- `positions` are the calls with the TIK in the source code.
- `domains` describes the domains of the listed messages.
- `plural-options` and `selectordinal-options` list the options a blank or outdated message needs for its `plural` and `selectordinal` arguments.

To add a language, run `toki generate{{.Flags}} -t <locale>` with a BCP 47 locale, as `-t de` or `-t pt-BR`. It creates the catalog with every message blank. Repeat `-t` for more languages.

## Translate a message

1. Read the `source` and the `description` of the message. When they leave doubt, read the code at its `positions` to see where the text appears.
2. Read the description of its domain in `domains`. It gives the tone and terms of its texts.
3. Set the translation as `message` in the JSON of `toki list` and pass the JSON to `toki apply` on stdin or as a file. It reads only `locale`, `id` and `message`. Pass the translations of all locales in one call:

```sh
toki apply{{.Flags}} <<'EOF'
{"messages": [
  {"locale": "de", "id": "msgbe2fefc496f64dfb", "message": "{var0, plural, one {# Datei kopiert} other {# Dateien kopiert}}"},
  {"locale": "fr", "id": "msgbe2fefc496f64dfb", "message": "{var0, plural, one {# fichier copié} many {# de fichiers copiés} other {# fichiers copiés}}"}
]}
EOF
```

`toki apply` writes the messages that pass its checks into the catalogs and regenerates the bundle. It fails with the rejected ones and the reasons: fix them and pass only them again. With `-json`, they are in `rejected`, each with its `errors`.

Keep the ICU arguments of the source message:

- Keep every argument, as `{var0}`, `{var1, number}` and `{var2, date, short}`, with its name and style. Move it to where the language puts it. The bundle formats numbers, dates, times and currencies for the locale of the catalog. `toki apply` rejects a translation that leaves out an argument or adds one.
- Give every `{varN, plural, ...}` the options that the language of the catalog has: `one` and `other` in English and German, `one`, `few`, `many` and `other` in Russian, Ukrainian and Polish, only `other` in Japanese, Chinese and Korean. `#` renders the number. `toki apply` rejects missing options and options the language doesn't have. `=0 {...}` matches exactly 0, in any language.
- `{varN, selectordinal, ...}` works the same with the ordinal options. English needs `one {#st} two {#nd} few {#rd} other {#th}`.
- A `{varN}` that comes from `{name}` carries the gender of the person it names. Where the language changes words with it, select on `varN_gender` with the options `male`, `female` and `other`, all 3 required, as Russian `{var0_gender, select, male {Уважаемый {var0}} female {Уважаемая {var0}} other {Здравствуйте, {var0}}}`. `other` covers a neutral gender and a person whose gender the code doesn't give.
- Write an apostrophe as `''`. Write `'{'` and `'}'` for braces, and `'#'` for `#` inside a plural option.
- Escape `"` as `\"` and `\` as `\\`, as JSON requires.

Write what a native speaker would write. Match the tone, the terms and the form of address, as German "Sie" or "du", of the translations already in the catalog. `toki list{{.Flags}} -locale de -status complete -match '(?i)file'` lists the German translations of the messages whose source message or translation contains "file". Keep labels about as long as the source. Leave product names and code as they are. When the tone or the form of address isn't settled, ask the user.

## Confirm outdated translations

Compare the `previous-source` of an outdated message with its `source`. Where its `message` still fits the new source, as after a typo fix, pass it to `toki apply` unchanged. Else correct it or translate the message anew. Passing the JSON of `toki list` to `toki apply` confirms the outdated messages that it selects as they are:

```sh
toki list{{.Flags}} -json -status outdated -match '(?i)connect' -limit 0 | toki apply{{.Flags}}
```

## Complete the default locale

A message in `{{.NativeCatalog}}` may need plural options that its TIK can't express, as English `one` for `{# files}`. `toki list{{.Flags}} -locale {{.DefaultLocale}}` lists such messages. Complete them with `toki apply`:

```json
{"locale": "{{.DefaultLocale}}", "id": "msgd1c9be5db1bc2f12", "message": "{var0, plural, one {# file} other {# files}} copied."}
```

Add only the missing options to such a message and keep the rest as Toki wrote it. `toki apply` rejects a change to a message that its TIK fully determines. Change its TIK in the source code instead.

## Check the translations

`toki lint{{.Flags}} -require-complete` fails while a catalog is incomplete. People can review translations in the editor that `toki edit{{.Flags}}` opens.

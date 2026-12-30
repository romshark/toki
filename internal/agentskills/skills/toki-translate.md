---
name: toki-translate
description: >-
  Translate the Toki catalogs of this module: draft translations of blank and
  incomplete ICU messages in the catalog_<locale>.arb files of {{.BundleDir}}
  for review, with the plural forms each language needs, apply drafts and add
  languages. Use when asked to translate the app, apply translations or add a
  language, or when toki reports a catalog below 100% completeness.
---

{{template "header"}}

# Translate Toki catalogs

Each locale has a catalog in `{{.BundleDir}}/`, named after the locale in lowercase with `_` in place of `-`, as `catalog_pt_br.arb` for `pt-BR`. `{{.NativeCatalog}}` holds the messages of the default locale `{{.DefaultLocale}}`, which Toki writes from the TIKs in the source code.

A catalog is a JSON file in the ARB format. It holds each message as an ICU message under its ID, and the metadata of the message under `@` and the ID. Read the catalogs with `toki list` and write translations with `toki draft`, not by hand.

## Run toki

{{template "run" .}}

## Find what to translate

A message with the value `""` is blank: readers of the catalog get the text in `{{.DefaultLocale}}` instead. A blank message whose TIK replaced a translated one is outdated: it keeps the translation of the old TIK for you to confirm. A message with arguments that its TIK doesn't give, without one that it does, with a plural or select option that isn't allowed or with a syntax error, is invalid, and `toki generate` fails on it. A message that lacks plural or select options is incomplete. `toki list` lists all 4, after `toki generate{{.Flags}}` added the new TIKs to the catalogs. `-json` groups them by TIK:

```sh
toki list{{.Flags}} -json -limit 20
```

```json
{
  "total": 37,
  "domains": {"app": "The web shop. Address the customer informally."},
  "tiks": [
    {
      "id": "msgbe2fefc496f64dfb",
      "source": "{var0, plural, one {# file} other {# files}} copied.",
      "description": "Status line after a copy finishes.",
      "domain": "app",
      "positions": ["cmd/app/copy.go:42:15"],
      "messages": {
        "de": {"status": "blank", "plural-options": ["one", "other"]},
        "fr": {"status": "blank", "plural-options": ["one", "many", "other"]}
      }
    }
  ]
}
```

- `total` counts the TIKs to do, of which `-limit` lists the first. Drafted messages stay in the list: after drafting their translations, list the next ones with `-offset`, as `-offset 20`. Applied ones leave it: after `toki apply`, run the same `toki list` again. `-locale`, `-domain` and `-id` narrow it, as `-locale de,fr`.
- `source` is the message in `{{.DefaultLocale}}`, `description` the comments above the calls and `context` the context of the TIK.
- `positions` are the calls with the TIK in the source code.
- `domains` describes the domains of the listed TIKs.
- `messages` holds the messages to do by locale. Their `status` is `blank`, `outdated`, `invalid` or `incomplete`.
- An incomplete message has its value in `message` and the options it lacks in `missing`. An invalid message has its value in `message` and why in `errors`. An outdated message has the translation of the old TIK in `message` and the source message of the old TIK in `previous-source`.
- `draft` holds a translation that nobody applied yet, by a person or an earlier run, which may be unfinished, invalid or empty. Leave such a message to the review of its draft unless the user asks you about it: `toki draft` rejects a translation that differs from the draft.
- `plural-options` and `selectordinal-options` list the options a blank or outdated message needs for its `plural` and `selectordinal` arguments.

To add languages, run `toki add{{.Flags}} <locales>` with BCP 47 locales, as `toki add{{.Flags}} de pt-BR`. It creates their catalogs with every message blank. To remove a language, delete its `.arb` file and run `toki generate{{.Flags}}`.

## Translate a message

1. Read the `source` and the `description` of the message. When they leave doubt, read the code at its `positions` to see where the text appears.
2. Read the description of its domain in `domains`. It gives the tone and terms of its texts.
3. Pass the translations to `toki draft` on stdin or as a file, as JSON that maps each ID to its translations by locale. Pass the translations of all locales and TIKs in one call:

```sh
toki draft{{.Flags}} <<'EOF'
{"msgbe2fefc496f64dfb": {
  "de": "{var0, plural, one {# Datei kopiert} other {# Dateien kopiert}}",
  "fr": "{var0, plural, one {# fichier copié} many {# de fichiers copiés} other {# fichiers copiés}}"
}}
EOF
```

`toki draft` writes the messages that pass its checks into the catalogs as drafts. It fails with the rejected ones and the reasons: fix them and pass only them again. With `-json`, they are in `rejected`, each with its `errors`. A message rejected with `the message has another draft` has a draft by a person or an earlier run: show the user that draft and yours, and leave the choice to them.

Keep the ICU arguments of the source message:

- Keep every argument, as `{var0}`, `{var1, number}` and `{var2, date, short}`, with its name and style. Move it to where the language puts it. The bundle formats numbers, dates, times and currencies for the locale of the catalog. `toki draft` rejects a translation that leaves out an argument or adds one.
- Give every `{varN, plural, ...}` the options that the language of the catalog has: `one` and `other` in English and German, `one`, `few`, `many` and `other` in Russian, Ukrainian and Polish, only `other` in Japanese, Chinese and Korean. `#` renders the number. `toki draft` rejects missing options and options the language doesn't have. `=0 {...}` matches exactly 0, in any language.
- Keep `{varN, ordinal}`, which writes the ordinal of the language, as 2nd in English and 2. in German. Where the sentence needs another gender or case, write the ordinals out with the ordinal options of the language, as French `{varN, selectordinal, one {#re} other {#e}}` for a feminine noun. Do so in Russian too, where `{varN, ordinal}` writes the number alone.
- `{varN_gender, select, other {{"{{varN}}}"}}` in the source is a `{name}`, which carries the gender of the person or thing it names. Where the language doesn't change words with it, write `{varN}` alone. Where it does, give the select the options `male`, `female` and `other`, all 3 required, as Russian `{var0_gender, select, male {Уважаемый {var0}} female {Уважаемая {var0}} other {Здравствуйте, {var0}}}`. `other` covers a neutral gender and a name whose gender the code doesn't give.
- Write an apostrophe as `''`. Write `'{'` and `'}'` for braces, and `'#'` for `#` inside a plural option.
- Escape `"` as `\"` and `\` as `\\`, as JSON requires.

Write what a native speaker would write. Match the tone, the terms and the form of address, as German "Sie" or "du", of the translations already in the catalog. `toki list{{.Flags}} -locale de -status complete -match '(?i)file'` lists the German translations of the messages whose source message or translation contains "file". Keep labels about as long as the source. Leave product names and code as they are. When the tone or the form of address isn't settled, ask the user.

## Draft, then apply

Write translations as drafts, which the bundle leaves out until someone applies them. Apply translations only when the user asks you to:

- `toki apply{{.Flags}} -drafts` applies the drafts, with the checks of `toki draft`, and regenerates the bundle. `-locale`, `-domain` and `-id` narrow it, as `-locale de`. Apply only the drafts that the user asked for.
- `toki apply{{.Flags}}` takes the input of `toki draft` and writes the translations into the catalogs right away. Use it in place of `toki draft` only when the user asks you to apply your translations without review.

## Confirm outdated translations

Compare the `previous-source` of an outdated message with its `source`. Where its `message` still fits the new source, as after a typo fix, pass it to `toki draft` unchanged. Else correct it or translate the message anew. Passing the JSON of `toki list` to `toki draft` drafts the outdated messages that it selects as they are:

```sh
toki list{{.Flags}} -json -status outdated -match '(?i)connect' -limit 0 | toki draft{{.Flags}}
```

## Fix invalid messages

A message turns invalid when someone edits or merges a catalog by hand. Its `errors` name the arguments it adds or leaves out, as `unknown argument {var1}, use {var0}`, the options that aren't allowed, as `argument var0: invalid option "few"` for a plural option that its language doesn't have, and syntax errors with their byte offset, as `invalid ICU message at index 11: unexpected token` for `Hallo {var0!`. Correct its `message` and pass it to `toki draft`. `toki generate` fails until the user applies the fix, but it still adds the new TIKs to the catalogs. `toki list{{.Flags}} -json -status invalid` lists them all.

## Complete the default locale

A message in `{{.NativeCatalog}}` may need plural options that its TIK can't express, as English `one` for `{# files}`. `toki list{{.Flags}} -locale {{.DefaultLocale}}` lists such messages. Complete them with `toki draft`:

```json
{"msgd1c9be5db1bc2f12": {"{{.DefaultLocale}}": "{var0, plural, one {# file} other {# files}} copied."}}
```

Add only the missing options to such a message and keep the rest as Toki wrote it.

A message with a `{name}` is complete, but `{{.DefaultLocale}}` may change words with its gender. Give its `varN_gender` select the options `male` and `female` too, as in a translation. A message with an `{ordinal}` may write it for a gender or case.

`toki draft` rejects a change to a message that its TIK fully determines. Change its TIK in the source code instead.

## Check the translations

`toki lint{{.Flags}} -require-complete` fails while a catalog is incomplete. Drafts count only once they're applied.

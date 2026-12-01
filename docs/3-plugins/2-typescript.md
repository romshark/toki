# TypeScript

The plugin `typescript` localizes TypeScript and JavaScript code, React's included: it adds its TIKs to the catalogs and generates a bundle of TypeScript modules for them. It finds the TIKs with the type checker of [TypeScript 7](https://github.com/microsoft/typescript-go), and the types of its bundle check every TIK and its arguments as you write them, in the editor and in `tsc`.

The [web components example](https://github.com/romshark/toki/tree/main/examples/webcomponents) serves a page from Go whose web components write their texts in the language of the page.

## Setup

1. Install the plugin:

   ```sh
   go install github.com/romshark/toki/cmd/toki-plugin-typescript@latest
   ```

   Or pin it in `go.mod` as a tool and set its command in [`toki.yml`](1-introduction.md#configuration):

   ```sh
   go get -tool github.com/romshark/toki/cmd/toki-plugin-typescript
   ```

   ```yaml title="toki.yml"
   plugins:
     - name: typescript
       command: [go, tool, toki-plugin-typescript]
   ```

2. Keep the packages of npm out of the Go module with an [ignore directive](https://go.dev/ref/mod#go-mod-file-ignore) in `go.mod`:

   ```
   ignore ./web/node_modules
   ```

3. Import the bundle where your TypeScript uses Toki, and run `toki generate`, which writes it.

Each `tsconfig.json` or `jsconfig.json` makes a project of the files in its directory and below, as far as no other one is closer. The bundle of a project is the directory `tokibundle` in its `rootDir`, or else in the directory that holds all of its source files, as `web/src/tokibundle` for `web/tsconfig.json` with `"include": ["src"]`. There, the bundle leaves the layout of the output of `tsc` alone.

## Writing texts

`match` returns a reader for the locale that best matches the locales it gets, in the order of preference, and falls back to the default locale. It imports the catalog of the locale on its first use. `t` returns a message:

```ts
import { match } from "./tokibundle/bundle_gen.js";

const tr = await match(document.documentElement.lang, ...navigator.languages);

// The number of messages in the inbox that the user hasn't read.
label.textContent = tr.t("You have {# unread messages}", count);
```

As in Go, the comment above a call describes its text for translators. The TIK must be a string constant, as a literal or a `const`. Each placeholder takes an argument of its type:

| Placeholder | Argument |
| --- | --- |
| `{text}` | `string` |
| `{name}` | `TString`, as `{ value: "Ada", gender: "female" }` |
| `{integer}`, `{number}`, `{# …}`, `{ordinal}` | `number` |
| `{date-…}`, `{time-…}` | `Date` |
| `{currency}` | `Currency`, as `{ amount: 4.5, currency: "EUR" }` |

The types of `t` parse the TIK, which lets TypeScript report a TIK that isn't a constant, an unknown placeholder and a missing, extra or mistyped argument as you write the call, before `toki generate` runs:

```
Argument of type 'string' is not assignable to parameter of type 'number'.
```

`toki generate` and `toki lint` check the calls as well.

In JSX, a comment in braces on the line above describes the text:

```tsx
<p>
  {/* The number of messages in the inbox that the user hasn't read. */}
  {tr.t("You have {# unread messages}", count)}
</p>
```

## JavaScript

A `jsconfig.json` makes a JavaScript project, as it does for `tsc` and editors. A `tsconfig.json` project reads its JavaScript files with `allowJs`.

JavaScript has no types to name the reader, which leaves the plugin the readers that TypeScript can infer: the result of `match`, and a reader that JSDoc gives a type, as `/** @param {import("./tokibundle/bundle_gen.js").Reader} tr */`. The plugin misses the calls of a reader of unknown type. Editors and `tsc` check the arguments of TIKs with `checkJs`.

The bundle is TypeScript, which the bundler of the project compiles, as Vite or esbuild do.

## The bundle

| File | What it holds |
| --- | --- |
| `bundle_gen.ts` | `match`, `locales`, `defaultLocale` and the types of the arguments. |
| `toki_gen.ts` | The runtime: the reader, the types that check TIKs and the formatting with `Intl`. |
| `catalog_<locale>_gen.ts` | The messages of a locale, compiled into functions. |

The modules import each other with the extension `.js`, or `.ts` if `tsconfig.json` sets `allowImportingTsExtensions` or `rewriteRelativeImportExtensions`. They use only erasable syntax, which lets Node run them.

A catalog that lacks a translation falls back to the catalog of the default locale. A TIK that the catalog of the default locale lacks, one that `toki generate` hasn't added yet, makes `t` throw. `setMissingTranslation` changes that.

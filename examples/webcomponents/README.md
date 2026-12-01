# Toki Example: Web Components

A Go server writes a page in the language that the browser prefers, or that the
query parameter `lang` picks. The web components on the page, written in
TypeScript, write their texts in the language of the page. Toki finds the TIKs of
both languages, Go itself and TypeScript with the plugin `typescript` that
[toki.yml](toki.yml) lists, and keeps their translations in the same catalogs.

- [main.go](main.go): the server.
- [web/src](web/src): the web components.
- [tokibundle](tokibundle): the catalogs and the Go bundle.
- [web/src/tokibundle](web/src/tokibundle): the TypeScript bundle, with the texts
  of the web components only.

`go.mod` pins toki and the plugin as tools. Generate the bundles, compile the web
components with TypeScript 7 and run the server in this directory:

```sh
go tool toki generate
(cd web && npm install && npm run build)
go run .
```

Then open http://localhost:8080, or http://localhost:8080/?lang=uk for Ukrainian.

The types of the TypeScript bundle check each TIK and its arguments as you write
them. A call like `tr.t("You have {# unread messages}", "3")` fails to compile:

```
Argument of type 'string' is not assignable to parameter of type 'number'.
```

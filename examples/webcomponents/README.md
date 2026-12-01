# Toki Example: Web Components

This example shows how one set of catalogs translates both a Go server and the
TypeScript web components on its page. Toki detects the TypeScript project in
`web` and runs the `typescript` plugin for it, at the version that `go.mod` pins
and [toki.yml](toki.yml) runs. The server picks the language of the page, and the
web components follow it.

## Run it

```sh
go tool toki generate
(cd web && npm install && npm run build)
go run .
```

Open http://localhost:8080 and switch the language with the links at the top.

## Change a text

1. Edit a text in [main.go](main.go) or in [web/src](web/src).
2. Run `go tool toki generate` to add it to the catalogs.
3. Translate it with `go tool toki edit`, or in `tokibundle/catalog_*.arb`
   followed by another `go tool toki generate`.
4. Run `npm run build` in `web` and restart the server.

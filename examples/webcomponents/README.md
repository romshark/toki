# Toki Example: Web Components

This example shows how one set of catalogs translates both a Go server and the
TypeScript web components on its page. Toki finds the texts in Go on its own and
in TypeScript with the `typescript` plugin that [toki.yml](toki.yml) sets up.
The server picks the language of the page, and the web components follow it.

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

# Introduction

Plugins provide Toki with support for programming languages other than Go. A plugin finds the TIKs in the source code of its language, checks how the code uses them and generates a bundle for it. All languages share the same catalogs, which gives a TIK one translation wherever the code uses it.

> [!NOTE]
> The project needs a `go.mod` file in its root. Toki keeps the catalogs in the Go bundle package.

| Plugin | Language | Command |
| --- | --- | --- |
| [`typescript`](2-typescript.md) | TypeScript | `toki-plugin-typescript` |

## Configuration

`toki.yml` in the module root lists the plugins of the module:

```yaml title="toki.yml"
plugins:
  - name: typescript
    # The directory of the source code, relative to the module root.
    # It defaults to the module root.
    source: web
    # The directory of the bundle that the plugin generates.
    bundle: web/src/tokibundle
    # The command that runs the plugin in the module root.
    # It defaults to toki-plugin-<name>, which the PATH holds.
    command: [go, tool, toki-plugin-typescript]
```

Each plugin needs a bundle of its own, outside of the Go bundle package.

`toki generate`, `toki lint`, `toki repair` and `toki edit` run the plugins. The bundle of a plugin holds the texts of its source code only, which keeps the texts of a server out of the scripts that it sends to browsers. The Go bundle holds the texts of all languages.

`toki generate` writes an empty bundle for a plugin whose bundle has no generated files yet, which lets the source code import the bundle before the plugin analyzes it.

> [!TIP]
> In a Go module, pin the version of a plugin with a [tool directive](https://go.dev/doc/modules/managing-dependencies#tools), as `go get -tool github.com/romshark/toki/cmd/toki-plugin-typescript`, and run it with `command: [go, tool, toki-plugin-typescript]`.

## Writing a plugin

A plugin is a program that serves the gRPC service of [`plugin.proto`](https://github.com/romshark/toki/blob/main/plugin/pluginpb/plugin.proto), which documents the protocol:

- Toki starts the plugin and speaks gRPC with it over the standard input and output of the plugin, which writes `toki-plugin toki.plugin.v1` on a line of its own before it serves. The plugin exits when Toki closes its standard input and writes its logs to its standard error.
- `Analyze` returns the TIKs of the source code with their positions and the comments that describe them for translators, and the errors in how the source code uses TIKs.
- `Generate` returns the files of the bundle, which Toki writes. Toki gives the plugin the messages of each catalog as parts, with the quoting of ICU resolved: text, arguments, plurals and selects.

A plugin written in Go serves the protocol with package [`plugin`](https://pkg.go.dev/github.com/romshark/toki/plugin):

```go
func main() {
	if err := plugin.Serve(new(server)); err != nil {
		log.Fatal(err)
	}
}
```

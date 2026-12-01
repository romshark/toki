# Introduction

Plugins provide Toki with support for programming languages other than Go. A plugin finds the TIKs in the source code of its language, checks how the code uses them and generates a bundle for it. All languages share the same catalogs, which gives a TIK one translation wherever the code uses it.

> [!NOTE]
> The project needs a `go.mod` file in its root. Toki keeps the catalogs in the Go bundle package.

## Supported languages

| Language | Extensions | Ecosystems | Plugin |
| --- | --- | --- | --- |
| Go | `.go` | Any Go program | Built in |
| [templ](https://templ.guide) | `.templ` | templ components, as of [Datapages](https://github.com/romshark/datapages) | Built in: templ generates Go code |
| [TypeScript](2-typescript.md) | `.ts`, `.tsx`, `.mts`, `.cts` | React, web components, Node | [`typescript`](2-typescript.md) |
| [JavaScript](2-typescript.md#javascript) | `.js`, `.jsx`, `.mjs`, `.cjs` | React, and other code that a bundler compiles | [`typescript`](2-typescript.md) |

Not supported yet: Vue and Svelte components, and TIKs in the templates of Go's `html/template`, which get their texts from Go code instead.

## Detection

Toki detects the languages of the module by the extensions of its files and runs the plugins of their languages, without configuration. Like the go command, it leaves out the files and directories whose names start with `.` or `_`, `testdata` and `vendor` directories and nested modules. It also leaves out `node_modules` directories, the files that git ignores and the paths that `ignore` lists in [`toki.yml`](#configuration).

A plugin groups the files of its languages into projects, each with a bundle of its own. The files in the directory of a project belong to it, whatever their extension, as the `eslint.config.js` of a TypeScript project.

`toki generate` writes the bundle of a project once its source code imports the bundle, and keeps it up to date from then on. Source code that doesn't use Toki gets no bundle. The bundle of a project holds the texts of its source code only, which keeps the texts of a server out of the scripts that it sends to browsers. The Go bundle holds the texts of all languages.

`toki generate`, `toki lint`, `toki repair` and `toki edit` run the plugins. They fail when they find the files of a plugin that isn't installed: without the plugin, `toki generate` would remove the messages of their texts from the catalogs. Install the plugin, or list the files under `ignore`.

They warn about the files of a language that no plugin supports, as Python or Rust, whose texts Toki can't find. `-json` lists them under `unsupported`.

## Configuration

`toki.yml` in the module root configures the plugins. Toki runs without it.

```yaml title="toki.yml"
plugins:
  # Overrides what it sets of the standard plugin typescript.
  - name: typescript
    # The command that runs the plugin in the module root.
    # It defaults to toki-plugin-<name>, which the PATH holds.
    command: [go, tool, toki-plugin-typescript]

  # Adds a plugin of your own for the files of its extensions.
  - name: ocaml
    extensions: [.ml, .mli]

  # Places the only project of a plugin instead of the projects the plugin finds.
  - name: lua
    command: [toki-lua]
    source: scripts
    bundle: scripts/tokibundle

# Paths, relative to the module root, that the detection leaves out.
# A directory leaves out its files.
ignore:
  - frontend/legacy
  - tools/release.py
```

Each project needs a bundle of its own, outside of the Go bundle package.

> [!TIP]
> In a Go module, pin the version of a plugin with a [tool directive](https://go.dev/doc/modules/managing-dependencies#tools), as `go get -tool github.com/romshark/toki/cmd/toki-plugin-typescript`, and run it with `command: [go, tool, toki-plugin-typescript]`.

## How Toki runs plugins

Toki starts a plugin as a subprocess for each call and stops it after the call:

```mermaid
sequenceDiagram
    participant Toki
    participant Plugin
    Note over Toki: Finds files by extension
    Toki->>Plugin: Discover(files)
    Plugin-->>Toki: Projects
    loop Each project
        Toki->>Plugin: Analyze(project)
        Plugin-->>Toki: TIKs and source errors
    end
    opt A project imports a missing bundle
        Toki->>Plugin: Generate(no messages)
        Plugin-->>Toki: Empty bundle
        Note over Toki: Writes it and starts over
    end
    Note over Toki: Updates the catalogs<br/>(toki lint stops here)
    loop Each project with texts or a bundle
        Toki->>Plugin: Generate(messages)
        Plugin-->>Toki: Bundle files
        Note over Toki: Writes them, removes stale ones
    end
```

## Writing a plugin

A plugin is a program that serves the gRPC service of [`plugin.proto`](https://github.com/romshark/toki/blob/main/proto/toki/plugin/v1/plugin.proto), which documents the protocol:

- Toki starts the plugin and speaks gRPC with it over the standard input and output of the plugin, which writes `toki-plugin toki.plugin.v1` on a line of its own before it serves. The plugin exits when Toki closes its standard input and writes its logs to its standard error.
- `Discover` gets the files of the module with the extensions of the plugin and groups them into projects, each with the directory of its source code and of its bundle.
- `Analyze` returns the TIKs of a project with their positions and the comments that describe them for translators, and the errors in how the source code uses TIKs. It fails with the code `FAILED_PRECONDITION` for source code that imports its bundle before the bundle exists. Toki then generates an empty bundle and calls `Analyze` again.
- `Generate` returns the files of the bundle of a project, which Toki writes. Toki gives the plugin the messages of each catalog as parts, with the quoting of ICU resolved: text, arguments, plurals and selects.

A plugin written in Go serves the protocol with package [`plugin`](https://pkg.go.dev/github.com/romshark/toki/plugin):

```go
func main() {
	if err := plugin.Serve(new(server)); err != nil {
		log.Fatal(err)
	}
}
```

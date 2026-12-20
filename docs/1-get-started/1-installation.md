---
suggested: true
---

# Installation

## Homebrew

On macOS, with [Homebrew](https://brew.sh):

```sh
brew install --cask romshark/tools/toki
```

## Go

With Go 1.27.5 or later:

```sh
go install github.com/romshark/toki/cmd/toki@latest
```

Or skip the install and run `go run github.com/romshark/toki/cmd/toki@latest` in place of `toki`.

## Release binaries

The [releases](https://github.com/romshark/toki/releases) hold binaries for Linux, macOS and Windows.

## The desktop editor

[`toki edit`](../3-reference/1-cli.md#edit) opens the editor in the browser. The editor is also a desktop app, a program of its own that needs cgo:

```sh
go install github.com/romshark/toki/cmd/editor@latest
```

Run `editor` in the module. On Linux, it needs the development packages of GTK 4 and WebKitGTK 6.0, as `libgtk-4-dev` and `libwebkitgtk-6.0-dev` on Debian and Ubuntu.

## Check the installation

```sh
toki version
```

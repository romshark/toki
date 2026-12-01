<a href="https://pkg.go.dev/github.com/romshark/toki">
    <img src="https://pkg.go.dev/badge/github.com/romshark/toki.svg" alt="Go Reference">
</a>
<a href='https://coveralls.io/github/romshark/toki?branch=main'>
    <img src='https://coveralls.io/repos/github/romshark/toki/badge.svg?branch=main&service=github' alt='Coverage Status' />
</a>

# Toki

Toki is an i18n framework for Go and a Textual Internationalization Key
([**TIK**](https://github.com/romshark/tik))
processor implementation.

`toki generate` parses the source code, lints it reporting any misuse or errors,
extracts localized texts and generates a localization bundle.
Package `github.com/romshark/toki` reads the localized texts. The main package
imports the bundle package, which makes its catalogs available to package `toki`.
`toki edit` opens a desktop editor app for comfortable manual translation editing.
[Plugins](docs/2-guide/4-plugins.md) add languages other than Go, such as
[TypeScript](docs/2-guide/5-typescript.md).

## Documentation

The documentation is at [romshark.github.io/toki](https://romshark.github.io/toki/),
built from [docs/](docs/README.md) with [docpages](https://github.com/romshark/docpages):

- [Installation](docs/1-get-started/1-installation.md)
- [Quick start](docs/1-get-started/2-quick-start.md)
- [Add languages](docs/1-get-started/3-add-languages.md)
- [Continuous integration](docs/1-get-started/4-ci.md)
- [Domains](docs/2-guide/1-domains.md)
- [Bundle files](docs/2-guide/2-bundle-files.md)
- [AI coding agents](docs/2-guide/3-ai-agents.md)
- [Plugins](docs/2-guide/4-plugins.md)
- [TypeScript](docs/2-guide/5-typescript.md)
- [CLI](docs/3-reference/1-cli.md)
- [TIK cheatsheet](https://romshark.github.io/tik/cheatsheet/)
- [TIK specification](https://github.com/romshark/tik/blob/main/SPECIFICATION.md)
- [Changelog](CHANGELOG.md)

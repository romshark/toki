<a href="https://pkg.go.dev/github.com/romshark/toki">
    <img src="https://pkg.go.dev/badge/github.com/romshark/toki.svg" alt="Go Reference">
</a>
<a href='https://coveralls.io/github/romshark/toki?branch=main'>
    <img src='https://coveralls.io/repos/github/romshark/toki/badge.svg?branch=main&service=github' alt='Coverage Status' />
</a>

# Toki

Toki is an i18n framework built on Textual Internationalization Keys
([**TIK**](https://github.com/romshark/tik)): the text in the source code is the
key of its translations.

`toki generate` finds the TIKs in the source code, checks how the code uses them,
keeps the catalogs up to date and compiles them into a bundle for each
programming language of the project. Toki supports Go out of the box and other
languages through [plugins](docs/3-plugins/1-introduction.md), such as
[TypeScript](docs/3-plugins/2-typescript.md). All languages share the same
catalogs. `toki edit` opens an editor for translating them.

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
- [Plugins](docs/3-plugins/1-introduction.md)
  - [TypeScript](docs/3-plugins/2-typescript.md)
- [CLI](docs/4-reference/1-cli.md)
- [TIK cheatsheet](https://romshark.github.io/tik/cheatsheet/)
- [TIK specification](https://github.com/romshark/tik/blob/main/SPECIFICATION.md)
- [Changelog](CHANGELOG.md)

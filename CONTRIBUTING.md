# Contributing

Please note we have a code of conduct,
please follow it in all your interactions with the project.

## Pull Request Process

1. Before submitting a pull request to this repository, please first discuss the change
   you wish to make via [issues](https://github.com/romshark/toki/issues),
   unless the change is trivial.
2. Update the documentation in [docs/](docs/README.md) with changes to the CLI,
   the generated bundle or the editor, and add an entry under `[Unreleased]` in
   [CHANGELOG.md](CHANGELOG.md), in the same commit. See the
   [changelog rules](.claude/skills/changelog/SKILL.md).
3. The versioning scheme we use is [SemVer v2.0.0](http://semver.org/).

## Development

Development needs the Go version in [go.mod](go.mod), and npm for `make dev-editor`.

The Makefile has these targets:

| Target | What it does |
| ------ | ------------ |
| `make`, `make all` | Runs `templ`, `test` and `vulncheck` |
| `make templ` | Regenerates the editor's `*_templ.go` files with the templ version the Makefile pins |
| `make test` | Runs `fmtcheck`, `lint` and the tests of the root package and `cmd/toki` |
| `make fmtcheck` | Fails when a file is not formatted with gofumpt |
| `make fmt` | Formats the code with gofumpt |
| `make lint` | Runs golangci-lint |
| `make vulncheck` | Runs govulncheck |
| `make dev-editor` | Runs `templ`, installs the editor's JavaScript dependencies and starts `datapages watch` |
| `make morpheus` | Bundles the Morpheus components that `MORPHEUS_COMPONENTS` lists into the editor's static assets |
| `make gen-example-large` | Generates a Toki project with 10,000 TIKs in `examples/largecodebase` for testing the editor |
| `make docs` | Builds the documentation site from `docs/` into `site/` with [docpages](https://github.com/romshark/docpages) and fails on mistakes such as a broken link |
| `make docs-serve` | Previews the documentation site on http://127.0.0.1:7340 and reloads it on changes |

`datapages watch` regenerates a template when its `.templ` file changes. After a templ upgrade, run `make` or `make templ` to regenerate all of them: the generated code of the old version does not compile with the new one.

Don't run `make` or `make templ` while `make dev-editor` runs. `templ generate` stops the dev server from rendering until you save a `.templ` file or restart the watch.

## Code of Conduct

### Our Pledge

In the interest of fostering an open and welcoming environment, we as
contributors and maintainers pledge to making participation in our project and
our community a harassment-free experience for everyone, regardless of age, body
size, disability, ethnicity, gender identity and expression, level of experience,
nationality, personal appearance, race, religion, or sexual identity and
orientation.

### Our Standards

Examples of behavior that contributes to creating a positive environment
include:

* Using welcoming and inclusive language
* Being respectful of differing viewpoints and experiences
* Gracefully accepting constructive criticism
* Focusing on what is best for the community
* Showing empathy towards other community members

Examples of unacceptable behavior by participants include:

* The use of sexualized language or imagery and unwelcome sexual attention or
advances
* Trolling, insulting/derogatory comments, and personal or political attacks
* Public or private harassment
* Publishing others' private information, such as a physical or electronic
  address, without explicit permission
* Other conduct which could reasonably be considered inappropriate in a
  professional setting

### Our Responsibilities

Project maintainers are responsible for clarifying the standards of acceptable
behavior and are expected to take appropriate and fair corrective action in
response to any instances of unacceptable behavior.

Project maintainers have the right and responsibility to remove, edit, or
reject comments, commits, code, wiki edits, issues, and other contributions
that are not aligned to this Code of Conduct, or to ban temporarily or
permanently any contributor for other behaviors that they deem inappropriate,
threatening, offensive, or harmful.

### Scope

This Code of Conduct applies both within project spaces and in public spaces
when an individual is representing the project or its community. Examples of
representing a project or community include using an official project e-mail
address, posting via an official social media account, or acting as an appointed
representative at an online or offline event. Representation of a project may be
further defined and clarified by project maintainers.

### Enforcement

Instances of abusive, harassing, or otherwise unacceptable behavior may be
reported by contacting the project team at [INSERT EMAIL ADDRESS]. All
complaints will be reviewed and investigated and will result in a response that
is deemed necessary and appropriate to the circumstances. The project team is
obligated to maintain confidentiality with regard to the reporter of an incident.
Further details of specific enforcement policies may be posted separately.

Project maintainers who do not follow or enforce the Code of Conduct in good
faith may face temporary or permanent repercussions as determined by other
members of the project's leadership.

### Attribution

This Code of Conduct is adapted from the [Contributor Covenant][homepage], version 1.4,
available at [http://contributor-covenant.org/version/1/4][version]

[homepage]: http://contributor-covenant.org
[version]: http://contributor-covenant.org/version/1/4/
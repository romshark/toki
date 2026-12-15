# Continuous integration

To make sure you never deploy broken or unfinished localizations, add Toki to your CI/CD pipeline:

```sh
go run github.com/romshark/toki/cmd/toki@latest lint -require-complete
```

`lint` fails on errors in the source code and the catalogs, and `-require-complete` fails on messages that aren't fully translated.

## Check that the bundle is up to date

`lint` writes no files. It fails when the catalogs lack a TIK of the source code, but not when they still hold the messages of removed TIKs or the generated Go files lag behind the catalogs. To catch that too, generate the bundle and fail if it changed:

```sh
go run github.com/romshark/toki/cmd/toki@latest generate -require-complete
git diff --exit-code
```

> [!IMPORTANT]
> The bundle and the [skills for AI coding agents](../2-guide/3-ai-agents.md) name the version of Toki that generated them. Run the same version in CI as locally, as `github.com/romshark/toki/cmd/toki@v1.2.3` in place of `@latest`. Another version changes the generated files and fails the check.

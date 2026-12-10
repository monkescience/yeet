# Migrating from release-please

Follow this guide to keep your existing version history and move release automation to yeet.
When you finish, your repository will use `.yeet.yaml` and your provider's yeet pipeline instead of the release-please workflow and manifest.

## Before you begin

Finish or close every open release-please PR.
You need the latest release tag to represent the version currently in your repository before yeet can calculate the next release correctly.

## Migrate

1. Remove the release-please workflow, `release-please-config.json`, and `.release-please-manifest.json`.
2. Run `yeet init`, then port your settings with the table below.
3. Rename extra-file markers from `x-release-please-*` to `x-yeet-*`.
4. Configure your provider token and pipeline using [Authentication](authentication.md) and [CI setup](ci.md).
5. Run `yeet release --dry-run`.
   Confirm that every current version matches its latest release-please tag before you enable the new pipeline.

yeet continues from existing git tags.
Set each `tag_prefix` to match the prior format, such as `v` for `v1.2.3` or `api-v` for `api-v1.2.3`.
The default `autorelease: pending` and `autorelease: tagged` labels are compatible with release-please.

An open release-please PR that still carries the configured pending label (`autorelease: pending` by default) blocks yeet until you finish, close, or relabel it.
Once its pending label is removed, yeet ignores release-please PR branches and only adopts branches matching its configured release branch (`yeet/release-*`).

Commit override markers are compatible, but yeet reads them only from final git commit messages.
A block that exists only in a PR body has no effect unless the provider copies it into the final commit.

## Config mapping

| release-please (`release-please-config.json`) | yeet (`.yeet.yaml`) |
|---|---|
| `packages.<path>` | `targets.<name>` with `type: path` and `path: <path>` |
| `include-v-in-tag`, `include-component-in-tag`, `tag-separator` | Per-target `tag_prefix`, such as `v` or `api-v` |
| `bump-minor-pre-major` | `pre_major_breaking_bumps_minor`, default `true` |
| `bump-patch-for-minor-pre-major` | `pre_major_features_bump_patch`, default `true` |
| `changelog-path` | `changelog.file` |
| `changelog-sections` | `changelog.include` plus `changelog.sections` |
| `extra-files` | `version_files` markers, or `format: json` with `json_pointer` |
| `pull-request-header` / `pull-request-footer` | `release.pr_body_header` / `release.pr_body_footer` |
| `label` | `release.labels.pending` |
| `release-label` | `release.labels.tagged` |
| `extra-label` | `release.labels.extra` |
| `pull-request-title-pattern` | `release.pr_title` |
| `group-pull-request-title-pattern` | `release.pr_title_group` |
| `release-as` config option | `Release-As` commit footer only |
| `prerelease` | Branch-scoped `release.channels` |
| `.release-please-manifest.json` | Not needed, versions come from git tags |
| `separate-pull-requests` | `release.pull_request_mode: independent`, see [Monorepo release units](release.md#monorepo-release-units) |

Translate title patterns to Go `text/template` syntax using [Titles, branches, and body](release.md#titles-branches-and-body).
Change lifecycle label names only after all in-flight releases are closed or finalized.

yeet has no language-specific `release-type` strategies.
List every versioned file explicitly.
JSON files use `format: json` and `json_pointer`.
YAML, TOML, and XML files use comment markers.
See [Version files](configuration.md#version-files).

## Changelog differences

yeet keeps the release-please version heading, `⚠ BREAKING CHANGES` section, and type sections, with these differences:

- A breaking entry shows the commit description. The `BREAKING CHANGE` footer text appears below it as a note.
- `release-note` fences add notes, quoted under the change they explain. See [Release notes](commits.md#release-notes).

Existing changelog entries are not rewritten.

## Marker mapping

| release-please | yeet |
|---|---|
| `x-release-please-version` | `x-yeet-version` |
| `x-release-please-major` / `-minor` / `-patch` | `x-yeet-major` / `-minor` / `-patch` |
| `x-release-please-start-version` | `x-yeet-start-version` |
| `x-release-please-end` | `x-yeet-end` |

## Related documentation

- [Documentation index](README.md)
- [Authentication](authentication.md)
- [CI setup](ci.md)
- [Configuration](configuration.md)

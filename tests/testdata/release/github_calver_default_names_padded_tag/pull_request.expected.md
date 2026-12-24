## ٩(^ᴗ^)۶ release created

## Release wave

Base branch: `main`
Targets: `api`, `web`

## api

Tag: `api/v2026.09.3` -> `api/v{{regex `\d{4}\.[1-9]\d?\.\d+`}}`
Bump: `minor`
Date: `{{regex `\d{4}-\d{2}-\d{2}`}}`
Compare: [api/v2026.09.3...{{regex `[0-9a-f]{40}`}}](http://127.0.0.1:{{regex `\d+`}}/testorg/testrepo/compare/api/v2026.09.3...{{regex `[0-9a-f]{40}`}})

### Features

- share auth client ([{{regex `[0-9a-f]{7}`}}](http://127.0.0.1:{{regex `\d+`}}/testorg/testrepo/commit/{{regex `[0-9a-f]{40}`}}))

## web

Tag: `none` -> `web/v{{regex `\d{4}\.[1-9]\d?\.\d+`}}`
Bump: `minor`
Date: `{{regex `\d{4}-\d{2}-\d{2}`}}`

### Features

- share auth client ([{{regex `[0-9a-f]{7}`}}](http://127.0.0.1:{{regex `\d+`}}/testorg/testrepo/commit/{{regex `[0-9a-f]{40}`}}))

<!-- yeet-release-manifest
{"base_branch":"main","targets":[{"id":"api","type":"path","tag":"api/v{{regex `\d{4}\.[1-9]\d?\.\d+`}}","changelog_file":"CHANGELOG.md"},{"id":"web","type":"path","tag":"web/v{{regex `\d{4}\.[1-9]\d?\.\d+`}}","changelog_file":"CHANGELOG.md"}]}
-->

_Auto-generated preview, edit `CHANGELOG.md` to customize release notes._

_Made with [yeet](https://github.com/monkescience/yeet) - yeet it._
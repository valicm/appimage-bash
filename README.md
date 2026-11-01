# AppImage packager

Build Linux AppImages from vendor tar.gz, tar.bz2, tar, or ZIP archives using a Go CLI or GitHub Action. Archives must have one enclosing directory, which is stripped as in the original Bash builder.

## GitHub Action

Existing `version_*` inputs, `APP_*` environment variables, release titles and `dist/` artifacts remain supported. The composite action compiles the Go CLI from the checked-out action revision with Go 1.25+, then runs it in the caller's workspace.

```yaml
permissions:
  contents: read
steps:
  - uses: actions/checkout@v4
  - name: Build
    id: build
    uses: valicm/appimage-bash@v2.0.2
    env:
      GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
    with:
      version_url: https://dl.pstmn.io/download/latest/linux64
      version_file: app/resources/app/package.json
      version_icon: icon_128x128.png
  - uses: actions/upload-artifact@v4
    if: steps.build.outputs.app_update_needed == 'true'
    with:
      name: AppImage
      path: dist/
```

To supply desktop values directly without an `app.desktop` file:

```yaml
- uses: valicm/appimage-bash@v2.0.2
  env:
    GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
  with:
    desktop_entry: |
      Name=Postman
      GenericName=Postman
      Exec=Postman %u
      Icon=Postman
      Categories=Development;
      StartupWMClass=Postman
      Comment=Postman REST Client
    version_url: https://dl.pstmn.io/download/latest/linux64
    version_file: app/resources/app/package.json
    version_icon: icon_128x128.png
```

`desktop_entry` accepts standard desktop entry fields, including localized values and action sections. The `[Desktop Entry]` header is optional; `Type=Application` is added if absent. Nonempty inline configuration takes precedence over a desktop file and does not copy neighboring `app*.desktop` files. Required fields are `Name`, `Exec` and `Icon`; `Icon` names the installed icon, while `version_icon` identifies its source in the archive.

| Input | Behavior |
| --- | --- |
| `publish_releases` | `false` by default; publish built artifacts to `latest` |
| `versioned_releases` | `false` by default; also publish `v<version>`; requires publishing |
| `keep_releases` | Retain this many managed versioned releases after publishing; `0` disables cleanup |
| `token` | GitHub token; defaults to `github.token`; publishing/deletion require `contents: write` |
| `desktop_entry` | Optional inline desktop entry values; replaces file-based configuration |
| `version_url` | Source archive URL; redirects and three download attempts supported |
| `version_file` | Version file relative to extracted payload |
| `version_icon` | Icon basename or relative path; ambiguous basenames fail |
| `version_directory` | Payload location inside AppDir; defaults to `usr/bin` |
| `version_bash` | Optional trusted Bash command receiving version file on stdin; existing `jq -r .version` works |
| `version_check` | `verify` (action default) compares latest GitHub release; `force` always builds |
| `version_only` | `version-only` skips packaging; default `update` builds if needed |
| `architecture` | `x86_64` (default) or `aarch64`; use a matching Linux runner and vendor archive |

JSON `version` and properties files containing `version=` are read natively when `version_bash` is omitted. Bash and any commands named by `version_bash` are required only for that compatibility option. Treat the command as executable workflow code.

Outputs: `app_update_needed`, `app_version`, and `appimage_path` (only when built). Legacy environment variables `APP_UPDATE_NEEDED`, `APP_NAME`, `APP_SHORT_NAME`, and `APP_VERSION` remain available to subsequent steps. An unchanged release exits successfully without building. A missing release (HTTP 404) triggers a first build; authentication, rate-limit and other API errors fail the action.

The release checker supports legacy titles such as `DBeaver CE AppImage 25.3.0` and version tags such as `v25.3.0`. Update information still targets the `latest` release tag, preserving the existing publishing contract. Publishing is opt-in through `publish_releases`; existing consumer publishing steps remain supported when this option is disabled.

## Optional publishing and retention

Publishing always updates the `latest` release. Enable versioned releases to also archive the same AppImage and available `.zsync` asset under `v<version>`. Update information continues to point to `latest`. Version checks still skip unchanged builds; use `version_check: force` to rebuild every run.

```yaml
permissions:
  contents: write
concurrency:
  group: appimage-releases
  cancel-in-progress: false
# Inside the existing build step's `with:` block:
# publish_releases: 'true'
# versioned_releases: 'true'
# keep_releases: '5'           # or '10'; default '0' disables cleanup
```

Remove the consumer's external release step when enabling `publish_releases` so two publishers do not overwrite each other. Both options default to false for compatibility. Publishing and cleanup require GitHub CLI (`gh`), available on GitHub-hosted Ubuntu runners, and a token with `contents: write`. See [the complete workflow](examples/releases.yml) for publishing with a separate cleanup job.

Cleanup can instead run independently on a schedule:

```yaml
name: Clean up AppImage releases
on:
  workflow_dispatch:
  schedule:
    - cron: '30 3 * * 0'
permissions:
  contents: write
concurrency:
  group: appimage-releases
  cancel-in-progress: false
jobs:
  cleanup:
    runs-on: ubuntu-latest
    steps:
      - uses: valicm/appimage-bash/cleanup@v2.0.2
        with:
          keep_releases: '10'
          # dry_run: 'true'  # preview without deleting
```

Retention counts only stable versioned releases marked by this packager, ordered by publication time (newest first). `latest`, drafts, prereleases and unrelated or legacy unmarked releases are preserved. Git tags are preserved when old releases and their assets are deleted. Any positive count is supported; `0` disables cleanup entirely. Cleanup after publishing runs only after both requested releases upload successfully; a separate job can run even when the version check skips building. Use the same concurrency group across publishing and cleanup workflows.

Existing managed version releases can be rebuilt and their matching assets replaced. A conflicting unmarked version release, draft or prerelease causes a failure rather than being overwritten. Matching assets on `latest` are replaced; other asset names remain, allowing multiple architectures. Asset replacement is not atomic: a failed upload may leave a release incomplete; rerun the build before cleanup. Immutable GitHub releases cannot be overwritten by this publishing mode.

CLI equivalents:

```sh
GITHUB_REPOSITORY=owner/repo ./bin/appimage --publish --versioned-releases --keep-releases 5
GITHUB_REPOSITORY=owner/repo ./bin/appimage --publish  # latest only
./bin/appimage cleanup --repo owner/repo --keep 10 --dry-run
./bin/appimage cleanup --repo owner/repo --keep 10
```

GitHub authentication uses `GH_TOKEN` or `GITHUB_TOKEN` (or existing gh authentication). Enterprise publishing/cleanup use gh's `GH_HOST` and enterprise authentication configuration. No releases are published or deleted during the local tests.

## Releasing the packager

Pushing a version tag such as `v2.0.2` runs tests, vet and formatting checks, builds both Linux binaries, verifies their SHA-256 sidecars, and creates a GitHub release with all four files. Release notes are generated from GitHub history. Tags such as `v2.1.0-rc.1` create prereleases without replacing the latest stable release.

After committing and pushing the changes:

```sh
git tag -a v2.0.2 -m "Release v2.0.2"
git push origin v2.0.2
```

Create the tag once; the workflow creates the release automatically. A release job rerun fails if that release already exists, rather than replacing its assets. These packager releases are separate from the consumer AppImage releases and are not subject to managed AppImage retention.

## Project workflow examples

Complete workflows with inline desktop values, `latest` and versioned publishing, and a separate cleanup job retaining 10 versioned releases:

- [VSCode](examples/vscode.yml)
- [Postman](examples/postman.yml)
- [DBeaver CE](examples/dbeaver-ce.yml)
- [GoLand](examples/goland.yml)
- [PhpStorm](examples/phpstorm.yml)

These workflows use native version parsing and need no desktop file, jq, ImageMagick or FUSE installation step. Build schedules run twice daily at staggered minutes. Push the updated action and create the `v2.0.2` tag (including its `cleanup` sub-action) before deploying these consumers.

### Keeping schedules active

[GitHub disables public-repository schedules after 60 days without repository activity](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#schedule). Scheduled builds alone should not be relied on to prevent this. The examples include an independent keepalive job that checks the default branch and pushes an empty bot commit after 45 days without a commit, even if the build job fails. Set the repository variable `APPIMAGE_KEEPALIVE=false` to disable it. Publishing releases and tags is not used as the keepalive signal.

The keepalive push requires `contents: write` and branch rules that permit it. It is a preventive measure, not recovery for an already disabled schedule; re-enable that workflow in GitHub Actions or with `gh workflow enable release.yml --repo owner/repo`. A user commit changing the cron schedule also reactivates an inactive schedule. For repositories that prohibit bot pushes, use an external scheduler to dispatch builds instead. No live workflows are enabled or pushed by the local migration.

## Standalone binary

```sh
go build -trimpath -o bin/appimage ./cmd/appimage
./bin/appimage                           # force build from app.desktop
GITHUB_REPOSITORY=owner/repo ./bin/appimage verify
GITHUB_REPOSITORY=owner/repo ./bin/appimage verify version-only
./bin/appimage --desktop app.desktop --output dist --arch x86_64
./bin/appimage --appimagetool /path/to/appimagetool
./bin/appimage --desktop-entry $'Name=Postman\nExec=Postman %u\nIcon=Postman\nVersionUrl=https://dl.pstmn.io/download/latest/linux64\nVersionFile=app/resources/app/package.json\nVersionIcon=icon_128x128.png'
```

The CLI also accepts inline values through `INPUT_DESKTOP_ENTRY`. Use `--desktop path/to/custom.desktop` for file-based configuration; `--desktop-entry` takes precedence when nonempty.

Flags precede positional compatibility arguments. Use `--help` for all options. `GITHUB_TOKEN` or `GH_TOKEN` authenticates release checks; `GITHUB_API_URL` supports GitHub Enterprise. No GitHub CLI, jq, wget, ImageMagick or Go installation is required to run the binary with native version parsing. Packaging requires Linux and appimagetool, which is downloaded automatically unless supplied explicitly. Downloaded appimagetool is run with `APPIMAGE_EXTRACT_AND_RUN=1` to avoid a build-time FUSE requirement. Tool and runtime downloads currently track upstream `continuous`; use a local tool for controlled builds.

CI builds standalone Linux amd64 and arm64 binaries and SHA-256 sidecars as workflow artifacts. To cross-compile locally:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o bin/appimage-linux-amd64 ./cmd/appimage
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o bin/appimage-linux-arm64 ./cmd/appimage
```

The legacy `bash build.sh [verify] [version-only]` entry point now compiles and invokes Go. It requires Go 1.25+ and this repository checkout, or `APPIMAGE_BINARY=/path/to/appimage`. Existing downloaded standalone copies of the old script are unaffected; downloading only the new wrapper requires `APPIMAGE_BINARY`.

Standalone configuration:

```desktop
[Desktop Entry]
Version=1.0
Type=Application
Name=PhpStorm
Exec=phpstorm.sh %f
Icon=Phpstorm
Categories=Development;IDE;
Terminal=false
StartupWMClass=jetbrains-phpstorm

VersionUrl=https://data.services.jetbrains.com/products/download?code=PS&platform=linux
VersionFile=product-info.json
VersionIcon=bin/phpstorm.png
VersionDirectory=opt/phpstorm
```

`INPUT_VERSION_*` environment variables override desktop properties when present. `Exec` must begin with an unquoted relative executable; simple fixed arguments and desktop field placeholders are supported. The generated AppRun executes the configured application directly, preserves user arguments and sets `APPDIR` and `PATH`. Desktop actions retain their original `Exec` entries. Additional `app*.desktop` files are copied, packaging properties removed, and `X-AppImage-Version` added. SVG icons are installed under `scalable`; bitmap icons are preserved without resizing. A raster `.DirIcon` is installed for current appimagetool. SVG inputs use a sibling PNG when available; otherwise install `rsvg-convert` or ImageMagick for rasterization, or select a PNG through `version_icon`. Builds use isolated temporary AppDirs and explicit underscore-normalized output paths; unrelated files in `dist/` remain untouched. Archive paths and links are confined to extraction root; special devices and duplicate files are rejected.

## Consumer review and GitHub findings

Reviewed local repositories in `~/DevOps/AppImages`: VSCode, Postman, DBeaverCE, GoLand and PhpStorm; GitHub issues and pull requests were checked on 2026-10-29. All five local consumer workflows now reference `v2.0.2` and use inline desktop values, optional built-in publishing to `latest` and versioned releases, and a cleanup job retaining 10 managed versioned releases. Existing tags are not changed by this implementation.

| Report | Handling |
| --- | --- |
| [VSCode #2: AppRun invokes appimagetool](https://github.com/valicm/VSCode-AppImage/issues/2) | Generated launcher directly names the configured executable; no remote AppRun download |
| [VSCode #5: missing version](https://github.com/valicm/VSCode-AppImage/issues/5) | All copied desktop entries include `X-AppImage-Version`; optional versioned publishing also supports `v<version>` tags |
| [Builder #1](https://github.com/valicm/appimage-bash/pull/1), [#6: spaces in update filenames](https://github.com/valicm/appimage-bash/pull/6) | Explicit output path and zsync pattern use underscores |
| [Builder #5: multiple desktop files and download retries](https://github.com/valicm/appimage-bash/pull/5) | All `app*.desktop` files copied; app name explicitly passed to tool; downloads retry from original URL |
| [Builder #2: FUSE and tool changes](https://github.com/valicm/appimage-bash/pull/2), [#3: zstd](https://github.com/valicm/appimage-bash/pull/3) | Current appimagetool, extract-and-run build mode, zstd compression |
| [VSCode #4: GTK file dialog crash](https://github.com/valicm/VSCode-AppImage/issues/4), [DBeaver #5: GTK startup crash](https://github.com/valicm/dbeaver-ce-appimage/issues/5) | Launcher avoids injecting GTK/pixbuf/library overrides; fixes are not claimed without GUI reproduction on affected systems |
| [VSCode #1: filepicker preferences](https://github.com/valicm/VSCode-AppImage/issues/1) | Requires application/desktop integration investigation; not resolved by packaging tests |
| [VSCode PR #8: sandbox option](https://github.com/valicm/VSCode-AppImage/pull/8) | Existing fixed `Exec` flags are preserved; no sandbox disabling flag is added automatically |
| [DBeaver #4: disabled schedule](https://github.com/valicm/dbeaver-ce-appimage/issues/4) | Consumer maintenance task; builder cannot reactivate a disabled workflow |

No issues or pull requests were returned for Postman, GoLand or PhpStorm. DBeaver's other reports include thanks and a runner/FUSE update; VSCode also has application-specific StartupWMClass and prerelease changes.

The five local consumer workflows have been migrated to the built-in publisher and `actions/upload-artifact@v4`, with obsolete external release and dependency-installation steps removed. Their unused `app.desktop` files have been removed; desktop values are defined entirely in the workflows. Matching copies are provided in `examples/`. Changes are local; push and tag the updated action as `v2.0.2` before pushing the consumer workflows.

## Validation

```sh
go test -race ./...
go vet ./...
```

Tests cover archive traversal and link escape rejection, desktop sections, native and Bash version parsing, legacy output variables, missing/unchanged/error release checks, multiple desktops, launcher arguments, and preserving unrelated artifacts. A local smoke build with real appimagetool produced and ran an x86_64 AppImage with spaces in its name and two desktop files. Full vendor GUI testing and aarch64 runtime testing remain outstanding.

MIT license; see [LICENSE](LICENSE).

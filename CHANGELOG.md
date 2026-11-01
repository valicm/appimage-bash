# Changelog

## [2.0.2]

### Changed

- Updated all workflow examples and current usage documentation to `v2.0.2`, including the cleanup sub-action.

### Fixed

- Publish the `.zsync` file again: appimagetool writes it to the working directory, so with the `dist/` output path it was never uploaded and `latest` kept a stale `.zsync` from the v1 build, breaking AppImageUpdate-style clients. Publishing now fails instead of uploading an AppImage without matching update metadata.

## [2.0.1]

### Changed

- Updated all workflow examples, consumer workflows and current usage documentation to `v2.0.1`, including the cleanup sub-action.

### Fixed

- Install a raster `.DirIcon` for current appimagetool: preserve SVG icons while using a companion PNG or an installed SVG rasterizer for thumbnails.
- Use bundled PNG icons in the PhpStorm and GoLand workflows and examples, compatible with the existing v2.0.0 action.

- Prefer exact payload-relative executable and icon paths before recursive basename lookup, allowing vendor launcher symlinks such as Postman alongside their real binaries.
- Use explicit current Postman executable and icon paths in its consumer workflow and matching example; these configuration changes also work with the existing v2.0.0 action.

## [2.0.0]

### Added

- Automatic packager GitHub releases on version-tag pushes, gated by Go checks and binary builds, with Linux amd64/arm64 binaries and verified SHA-256 sidecars. Prerelease tags are published as prereleases.

- Complete VSCode, Postman, DBeaver CE, GoLand and PhpStorm workflow examples with inline desktop configuration, latest and versioned releases, and retention of 10 managed versioned releases.
- Independent workflow keepalive jobs that create an empty bot commit after 45 days without a default-branch commit, with a repository-variable opt-out and documented branch-permission requirements.

- Optional GitHub publishing that always updates `latest` and can also archive builds as `v<version>` releases.
- Configurable versioned release retention (for example, keep 5 or 10; `0` disables cleanup), preserving `latest`, unrelated releases and Git tags.
- A standalone `cleanup` CLI command with dry-run support, a dedicated cleanup action, and an example workflow with separate build and cleanup jobs.

- Inline desktop entry values through the GitHub Action `desktop_entry` input, CLI `--desktop-entry` flag or `INPUT_DESKTOP_ENTRY` environment variable, allowing builds without an `app.desktop` file.

- Go CLI for packaging vendor tar.gz, tar.bz2, tar and ZIP archives as AppImages.
- Native version parsing for JSON `version` fields and `version=` properties, with support for existing `version_bash` commands.
- CLI options for desktop configuration, output directory, architecture, local appimagetool and version-only checks.
- Linux amd64 and arm64 binary builds with SHA-256 sidecars in CI.
- Support for multiple `app*.desktop` files and `X-AppImage-Version` metadata.
- Tests for archive confinement, version parsing, release checks, launcher arguments, desktop files and download retries.

### Changed

- Pinned all consumer workflows, workflow examples and usage documentation to `v2.0.0`, including the cleanup sub-action.
- Removed unused `app.desktop` files from the five migrated consumer repositories and updated their build documentation.

- Migrated the local VSCode, Postman, DBeaverCE, GoLand and PhpStorm consumer workflows to inline desktop values, built-in latest and versioned publishing, retention of 10 versions, and independent keepalive jobs; matching YAML files are included in `examples/`.

- GitHub Action now builds and runs the Go packager while preserving existing `version_*` inputs, `APP_*` environment variables and `dist/` output.
- `build.sh` now delegates to Go and retains positional `verify` and `version-only` arguments. It requires Go 1.25+ with a repository checkout, or an existing binary supplied through `APPIMAGE_BINARY`.
- Action outputs use `$GITHUB_OUTPUT`, with additional `app_version` and `appimage_path` outputs.
- Builds use isolated temporary directories and preserve unrelated workspace and output files.
- Downloads retry from the original URL, including after redirect failures.
- appimagetool runs in extract-and-run mode to avoid requiring FUSE during packaging; zstd compression remains enabled.
- SVG icons use the scalable icon directory; bitmap icons are preserved without an ImageMagick dependency.

### Fixed

- Generated AppRun directly executes the configured application, avoiding the downloaded launcher failure reported in [VSCode #2](https://github.com/valicm/VSCode-AppImage/issues/2).
- AppImage filenames and zsync update patterns consistently replace spaces with underscores.
- Desktop action sections no longer override the main application's name or executable during configuration parsing.
- Archive extraction rejects escaping paths and symlink chains, special devices and duplicate files.
- Missing releases trigger an initial build; authentication, rate-limit and other release API failures stop the build.
- Ambiguous executable and icon matches produce explicit errors.

### Documentation and validation

- Reviewed the VSCode, Postman, DBeaverCE, GoLand and PhpStorm consumer repositories and their GitHub issues and pull requests; findings and migration notes are recorded in README.md.
- Passed race tests, `go vet`, workflow lint and Bash syntax checks.
- Built Linux amd64 and arm64 binaries and successfully built and ran a real x86_64 AppImage with spaces in its name and multiple desktop files.
- Vendor GUI testing, reported GTK crashes and aarch64 runtime testing remain outstanding. Consumer workflow changes are local; existing release tags were not changed.

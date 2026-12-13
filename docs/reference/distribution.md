# Distribution Strategy

## Principle

Meet developers where they already are. Every developer should be able to install csaw with a command they already know.

## Channels

Handled by GoReleaser from a single `.goreleaser.yml`, triggered by a git tag.

| Channel | Command | Audience |
|---|---|---|
| GitHub Releases | Download binary | Everyone (baseline) |
| Homebrew Cask | `brew install --cask NicholasCullenCooper/tap/csaw` | macOS and Linux devs |
| Scoop | `scoop install csaw` | Windows devs |
| PyPI | `uv tool install csaw` | Python ecosystem / cross-platform |

**Repos:**
- `NicholasCullenCooper/homebrew-tap` — GoReleaser auto-populates the cask on release
- `NicholasCullenCooper/scoop-bucket` — GoReleaser auto-populates the manifest on release

**Homebrew on macOS** — the binaries are not notarized by Apple, and Homebrew marks every cask download (`com.apple.quarantine`), so macOS refuses to run a new install or upgrade until that mark is removed. From the release after v0.13.1 the cask prints the command when it installs (`caveats` in `.goreleaser.yml`), and the README and the guide's troubleshooting table repeat it; `go test ./internal/docs` holds them to the same command. The cask does not remove the mark itself. GoReleaser documents a post-install hook that would, and describes it as a bypass of a macOS protection; Homebrew's own cask repository does not accept casks that need one, and Homebrew dropped its `--no-quarantine` switch for the same reason. Notarizing ends the problem properly: it needs an Apple developer account, with its credentials as secrets of this repository, and GoReleaser can then sign and notarize in the release workflow.

**PyPI** — uses [go-to-wheel](https://github.com/simonw/go-to-wheel) to package compiled Go binaries as Python wheels. Each wheel embeds the binary for a specific platform (e.g., `macosx_11_0_arm64`, `manylinux_2_17_x86_64`). pip/uv automatically selects the correct wheel. A thin Python wrapper calls `os.execvp()` to run the embedded binary. Build script: `scripts/build-pypi-wheels.py`, which builds the binary the way `.goreleaser.yml` does (`-trimpath`, the same ldflags, no cgo), so a wheel holds the same binary as the archive for its system, and which fails when any of the eight platforms does not build (go-to-wheel on its own only warns). Published via trusted publishing (OIDC) in the `pypi` job of the release workflow.

### Not offered

Native Linux packages (deb, rpm, apk), winget, and AUR are each a few lines of GoReleaser config; add one when someone can't install with the channels above. Docker images don't fit: csaw works on the user's own files and git checkouts.

## Release workflow

One GitHub Actions workflow triggered by pushing a version tag.

### How to cut a release

1. **Ensure main is clean and CI has passed.** All commits should already be on `origin/main`.

2. **Choose the version.** Follow semver:
   - **Patch** (`v0.1.1`): bug fixes, small additions that don't change behavior
   - **Minor** (`v0.2.0`): new features, new commands, new config surface
   - **Major** (`v1.0.0`): breaking changes to CLI, config format, or mount behavior

3. **Tag and push:**
   ```bash
   git tag -a v0.1.1 -m "v0.1.1: short description of what changed"
   git push origin v0.1.1
   ```

4. **Verify the release.** Check that all three jobs of the GitHub Actions run passed, look at the GitHub Release page, and check one archive against its signed record:
   ```bash
   gh release download v0.1.1 --repo NicholasCullenCooper/csaw --pattern '*_linux_amd64.tar.gz'
   gh attestation verify csaw_0.1.1_linux_amd64.tar.gz --repo NicholasCullenCooper/csaw
   ```

The tag push triggers the full pipeline automatically:

```
git tag -a v0.1.1 -m "..." && git push origin v0.1.1

  release job (GoReleaser):
    ├── Cross-compile (linux/mac/win x amd64/arm64)
    ├── One SBOM per archive (syft, SPDX)
    ├── GitHub Release + checksums + changelog
    ├── Homebrew cask → NicholasCullenCooper/homebrew-tap
    └── Scoop manifest → NicholasCullenCooper/scoop-bucket

  attest job (runs after release):
    └── Signed build record for every file in checksums.txt

  pypi job (runs after release):
    ├── go-to-wheel builds 8 platform wheels
    └── Trusted publishing (OIDC) → pypi.org/project/csaw
```

### What a release lets its users check

The `attest` job gives `actions/attest` the `checksums.txt` GoReleaser wrote, and GitHub signs one build record naming every archive and SBOM in it. [SECURITY.md](../../SECURITY.md#checking-a-download) tells users how to check a download and what the record does not cover.

- The job holds the signing permission (`id-token: write`, `attestations: write`) alone. The `release` job, which runs GoReleaser with the token for the tap and the bucket, has `contents: write` and nothing else.
- If `attest` fails, the release and PyPI are already out, and neither waits for it. Run the job again within 30 days, from the Actions page ("Re-run failed jobs") or with `gh run rerun <run-id> --failed`. Nothing is rebuilt: the job reads the checksums the `release` job handed on.
- If `release` fails after it has published the GitHub release, `attest` and `pypi` are skipped and nothing has reached PyPI. This happened at v0.11.0: `PUBLISH_TOKEN` had lapsed and GitHub answered 401 for the tap and the bucket. Fix the cause, turn the half-made release into a draft (`gh release edit <tag> --draft`), and start the whole run again (`gh run rerun <run-id>`). GoReleaser looks for a published release of the tag, does not see the draft, and makes a new one; the archives come out the same bytes. Delete the draft afterwards. A rerun onto the published release was not tried: `replace_existing_artifacts` is off, so GoReleaser is not expected to replace the files already there.
- `PUBLISH_TOKEN` is a personal access token that can write the contents of the tap and the bucket, stored as a secret on this repository. Nothing checks it ahead of a tag.
- GoReleaser needs `syft` to write the SBOMs. The workflow installs it; a release run by hand needs it installed too.
- Both workflows name every action by its full commit, with the version it stood for in a comment, and GoReleaser by exact version, the same one in CI and in the release. `go test ./internal/docs` fails on a tag, a branch, a range, or `latest`. To move one forward, look up the commit the new version's tag points at (`gh api repos/<owner>/<repo>/commits/<tag> --jq .sha`), change it everywhere it appears, and let CI's `release-build` job show the release still builds. The PyPI job's two other tools are named by exact version too, the same in CI and in the release: `uv` in the setup action's `version`, and `go-to-wheel` in `uv run --with go-to-wheel==<version>`. PyPI does not let a published version's files be replaced, so the version is enough to name them. The uv cache is off in both jobs. So is Go's, in every job that builds a release (`cache: false` on `actions/setup-go` in the release workflow and in CI's `release-build`): Go keeps the version it worked out for a commit in its module cache, so a cache left by a build made before the tag existed gives the build at the tag another version string and other bytes. `TestReleaseBuildsStartWithNoGoCache` fails when one of those steps leaves the cache on.
- The build keeps the machine out of what it makes (`-trimpath`, the commit's time on every archive member, `root` as the owner), so the same commit gives the same archives on another machine: two folders on one machine, and a Linux and a macOS runner with the same Go and GoReleaser, were compared and gave the same six. An SBOM carries the time it was written and is different on every run.

### Checking the release build before a tag

The release workflow runs only for a tag, so CI builds the release on every pull request without publishing it: the `release-build` job checks the GoReleaser configuration, runs `goreleaser release --snapshot`, and then tests what came out (every archive and SBOM is in `checksums.txt` with the right hash, the archives hold what they should, each SBOM lists csaw's modules). It then builds the PyPI wheels the way the release's `pypi` job does, with the snapshot's version, and tests them (`TestReleaseWheels`): the eight wheels and nothing else, each with the files and metadata a wheel needs, a record of its files that is true, and a binary that is byte for byte the one in the archive for the same system. It also checks that nothing has changed the checked-out tree before or after the build: a real release refuses a changed tree, and a snapshot does not. `go test ./internal/docs` checks, on every run, that the jobs of the release workflow fit together.

The one step no check runs ahead of a release is the signing itself. It was tried once by hand, on 2026-12-08: a temporary workflow on a temporary branch built a snapshot, ran the `attest` job's steps on it, and checked an archive and its SBOM against the record. That left one record in the repository's attestation list for files that are not a release (`csaw_0.10.0-SNAPSHOT-011cf29_*`), signed by a workflow, `attest-check.yml`, that is no longer in the repository. Doing it again leaves another, so it is not something to repeat for each change.

To try the rest by hand:

```bash
goreleaser check
goreleaser release --snapshot --clean --skip=publish
CSAW_RELEASE_DIST="$PWD/dist" go test -count=1 -run TestReleaseBuild ./internal/docs
```

And the wheels, which needs `uv` and fetches `go-to-wheel` from PyPI (use the version the workflows name):

```bash
uv run --with go-to-wheel==0.2 python scripts/build-pypi-wheels.py "$(jq -r .version dist/metadata.json)"
CSAW_RELEASE_DIST="$PWD/dist" CSAW_RELEASE_WHEELS="$PWD/dist/pypi" go test -count=1 -run TestReleaseWheels ./internal/docs
```

## Version injection

GoReleaser sets the version at build time via ldflags:

```yaml
# .goreleaser.yml
builds:
  - ldflags:
      - -s -w -X main.version={{.Version}}
```

This populates the `version` variable in `cmd/csaw/root.go` that `csaw version` prints.

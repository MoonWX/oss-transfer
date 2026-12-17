# Releases

[中文](RELEASING.zh-CN.md)

Push a `v*` tag to publish a version. The release workflow waits for CI on the tagged commit, takes the packages and image that CI built, uploads them to JD Cloud OSS and Docker Hub, and publishes the GitHub Release.

## Publish a version

1. Update `VERSION` to `<version>` or `<prerelease-version>`.
2. Commit the change.
3. Tag that commit and push the commit and the tag together.

```sh
version=$(cat VERSION)
git tag -a "v$version" -m "OSS Transfer v$version"
git push --atomic origin main "v$version"
```

`--atomic` updates both refs or neither. You do not need to wait for CI first: the release run waits up to 65 minutes for the `main` CI run on that commit, checks it every 5 seconds and starts publishing as soon as it passes. If that CI run fails, the release run fails without publishing anything. A default push run takes a little over 7 minutes and publishing about one more, so a release is usually public about 8.5 minutes after the push.

Do not push to `main` again until that CI run finishes: a newer push cancels it, and the release run then fails unless the cancelled run qualifies as described below. In that case, wait for the newer push's CI run to finish, then rerun the cancelled CI run (a rerun joins the same concurrency group and would cancel a run still in progress) and retry publication.

The tag must match `VERSION` and point to the commit you intend to publish. Use a new version number when changing a published release.

The GitHub Release is created as a draft while OSS and Docker Hub upload, and made public only after both succeed. A failed release run can leave a draft; the next run for that tag reuses it.

### Fix a release before it is published

If CI fails and a fix is needed, commit the fix and move the tag to it. Only do this while the GitHub Release is missing or still a draft; the new run overwrites any OSS files and Docker Hub tags an earlier run uploaded for that version. First cancel any release run for the tag that is still in progress, so it cannot publish the old commit:

```sh
gh run list --workflow release.yml --limit 5
gh run cancel <run-id>
```

Then move the tag and push it with the fix:

```sh
version=$(cat VERSION)
git tag -fa "v$version" -m "OSS Transfer v$version"
git push --atomic origin main "+refs/tags/v$version"
```

The `+` forces only the tag. The tag push starts a new release run, which waits for CI on the fix commit.

If CI failed for a reason unrelated to the code, rerun the failed CI jobs instead, then retry publication as described below.

For a change to `VERSION` alone, CI reuses passing tests from a code-identical ancestor on `main`. It still rebuilds all archives and the image, checks the packaged program versions, and verifies checksums and image identity. Changes to code, dependencies, installers or workflows run the default suite. If no passing baseline can be verified, CI runs the default suite.

Default CI tests seven platforms: the six native ones and FreeBSD amd64. Every Go test runs on Linux amd64; the other platforms run the platform-sensitive part, and FreeBSD runs the core transfers instead of every transfer scenario. The three QEMU platforms (Linux ARMv7, riscv64 and loong64) run only in the nightly and manual full runs, so a release never waits for them; those runs cover every test on all ten tested platforms and do not gate publication (see [Test scope](acceptance/README.md#test-scope)). FreeBSD arm64 archives are built and checked, but their runtime tests are optional. Run the complete FreeBSD arm64 suite separately with:

```sh
gh workflow run ci.yml --ref main -f freebsd_arm64=true
```

This runs one FreeBSD arm64 acceptance job without repeating the other platforms. It does not gate publication; releases use the default `main` CI run.

The release workflow selects artifacts by commit and CI run ID. Only push runs on `main` qualify; pull-request, nightly and manual runs are excluded. A cancelled version-only run can supply artifacts only when both build jobs passed, no test failed, and a code-identical ancestor has passing CI. Artifacts expire after seven days. If they have expired, rerun the matching CI run.

To retry publication for an existing tag using the current release workflow, run:

```sh
gh workflow run release.yml --ref main -f tag="v$(cat VERSION)"
```

This keeps the tag and its artifacts unchanged.

## Publish a beta

A prerelease is any version with a SemVer prerelease suffix, such as `<prerelease-version>`. Publish it exactly like a stable release: set `VERSION`, commit, tag `v<prerelease-version>` and push. Use dot-separated identifiers so ordering is predictable (`beta.2` before `beta.10`, `beta` before `rc`, every prerelease before `<version>`). Do not use build metadata (`+...`), leading zeros in numeric identifiers (`beta.01`), or a `-dev` suffix, which is reserved for unreleased builds; such versions cannot be installed online.

What a beta touches:

- GitHub creates the release as a **prerelease** and does not mark it latest.
- OSS uploads only the versioned directory `oss-transfer/v<prerelease-version>/`. `oss-transfer/latest/` keeps pointing at the last stable release.
- Docker Hub receives only the exact tag `<prerelease-version>`; `X.Y`, `latest` and other aliases stay on the stable release.

What it does not touch: default installer runs, **Check for updates** in the console, `update check` in the CLI and Compose files using `latest` all keep resolving the latest stable release. No installation is offered a prerelease.

To try a beta:

- New installation: run the installer with `--version <prerelease-version>` (PowerShell `-Version <prerelease-version>`), or set `OSS_TRANSFER_IMAGE=moonwx/osstransfer:<prerelease-version>` for Compose. See [installing a specific version](../docs/install.md#install-a-specific-or-prerelease-version).
- Existing managed installation: open `/tools?tab=updates&channel=prerelease` in the console, or run `oss-transfer-cli update master --version <prerelease-version> --allow-prerelease --yes`. Agents can then follow the Master's version. See [prerelease updates](../docs/operations.md#try-a-prerelease).

When the stable `<version>` is published, installations running any `<prerelease-version>` prerelease are offered it by the normal update check, because a release outranks its prereleases.

## Published files

GitHub Release has 17 assets. These include the eleven archives for the [supported platforms](../deploy/native/platforms.json), `manifest.tsv`, `SHA256SUMS`, three installers (`install.sh`, `native-install.sh` and `Install.ps1`) and the manual launcher `oss-transfer-run.sh`.

The Linux, macOS and Windows amd64 and arm64 packages include an optional queue component in the CLI. Native acceptance runs `queue export` and checks architecture, version, build time, checksums and receiver configuration. The package root and checksum format remain compatible. Run `bash eventqueue/build.sh` for a standalone build.

Each OSS version directory stores the same files plus `release.json`. The installer downloads one platform archive and extracts the service and CLI. For example, Linux amd64 uses `oss-transfer-linux-amd64.tar.gz`. The Docker image uses the tested Linux binaries.

Installers, the online updater and the join command first try JD Cloud's internal endpoint (`moonwx.s3-internal.cn-north-1.jdcloud-oss.com`, the same bucket) and use it wherever it answers. Otherwise they choose OSS for a mainland Chinese public IP and GitHub elsewhere. GitHub downloads use the release API's archive digest and the installer from the commit recorded in that archive; OSS uses its versioned manifest. Explicit source and local package options skip both the internal attempt and location detection, so a release check made from a host that reaches the internal endpoint names `--source github` or `--source jdoss` to exercise the public sources. An installer run from a file (not piped) that finds release files beside itself or in the current directory installs from them and never goes online, unless `--source github|jdoss` or `--release-url` (PowerShell `-Source`, `-ReleaseUrl`) asks for a download; see [Offline installation](../docs/offline-install.md).

| Version | OSS location | GitHub | Docker Hub tags |
| --- | --- | --- | --- |
| `vX.Y.Z` | `oss-transfer/vX.Y.Z/` | Release | `X.Y.Z`, `X.Y`, `latest` |
| `vX.Y.Z-rc.N`, `vX.Y.Z-beta.N` | `oss-transfer/vX.Y.Z-rc.N/` | Prerelease | `X.Y.Z-rc.N` |

A stable release also uploads every file of its version directory to `oss-transfer/latest/`, so that fixed URL always holds the complete latest stable release. Online installers read `latest/manifest.tsv` only to pin that version, and Masters checking for updates through OSS read `latest/release.json`; both then download from the versioned directory. Prereleases leave `latest` unchanged. Compose uses `latest` for stable releases and the exact image tag for a prerelease.

The old `osstransfer/` tree remains available for clients released before v4.1.8. New releases use `oss-transfer/`.

## Credentials

Set these repository secrets before releasing:

| Destination | Address | Secrets |
| --- | --- | --- |
| JD Cloud OSS | `moonwx.s3.cn-north-1.jdcloud-oss.com/oss-transfer/` | `JDOSS_AK`, `JDOSS_SK` |
| Docker Hub | `moonwx/osstransfer` | `DOCKER_USERNAME`, `DOCKER_PAT` |

Publishing uses GitHub-hosted `ubuntu-latest` runners. See [release.yml](workflows/release.yml) for the job order and timeouts and [publish-oss.py](../deploy/native/publish-oss.py) for the OSS upload order. OSS uploads the version directory eight files at a time, then checks its file list, sizes and MD5 ETags before it touches `latest/`. For a stable release it next uploads the archives, installation scripts and `SHA256SUMS` to `latest/`, and only then writes `manifest.tsv` followed by `release.json`, so a client never reads metadata that names a missing file. It then deletes retired files and archives of platforms no longer released from `latest/` and checks that directory the same way. Only one OSS publication runs at a time, even for different tags.

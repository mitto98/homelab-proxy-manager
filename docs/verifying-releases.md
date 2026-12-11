# Verifying a release

Every release is signed by the GitHub Actions run that built it, using
[cosign](https://docs.sigstore.dev/cosign/overview/) in keyless mode: there is no
signing key to steal or lose, and the signature says "this was produced by the
`release.yml` workflow of `mitto98/homelab-proxy-manager` for tag `vX.Y.Z`".

You need cosign v3 or newer. Replace `vX.Y.Z` with the release tag.

## Release files

The archives and packages are covered by `checksums.txt`, which is signed. Download
`checksums.txt`, `checksums.txt.sigstore.json` and the file you want from the
release page, then:

```sh
cosign verify-blob \
  --certificate-identity 'https://github.com/mitto98/homelab-proxy-manager/.github/workflows/release.yml@refs/tags/vX.Y.Z' \
  --certificate-oidc-issuer 'https://token.actions.githubusercontent.com' \
  --bundle checksums.txt.sigstore.json checksums.txt
sha256sum --check --ignore-missing checksums.txt
```

The first command must print `Verified OK`; the second must say `OK` for your file
(`--ignore-missing` skips the files you did not download). Check both: the
signature proves the checksums are the project's, the checksum proves your file is
the one listed.

Check that the `sha256sum` output names your file: with `--ignore-missing` it prints
nothing (and exits 0) for a file whose name `checksums.txt` does not list. Release
file names never contain `~` for that reason: a prerelease package is named, for
example, `homelab-proxy-manager-X.Y.Z.rc.1-1.x86_64.rpm`.

To accept any release tag instead of one version, replace
`--certificate-identity '...'` with:

```sh
  --certificate-identity-regexp '^https://github.com/mitto98/homelab-proxy-manager/\.github/workflows/release\.yml@refs/tags/v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'
```

The pattern is anchored on purpose: a loose one (no `^` or `$`) would also accept
an identity from a fork or from another workflow.

With cosign v2 the bundle is in the new format only if you add
`--new-bundle-format` to `verify-blob`; upgrading to v3 is simpler.

## Docker image

Verify by digest, not by tag: a tag such as `latest` can be moved to another image,
a digest cannot. Look the digest up once, verify it, and run that digest:

```sh
docker buildx imagetools inspect ghcr.io/mitto98/homelab-proxy-manager:X.Y.Z   # prints "Digest: sha256:..."

cosign verify \
  --certificate-identity 'https://github.com/mitto98/homelab-proxy-manager/.github/workflows/release.yml@refs/tags/vX.Y.Z' \
  --certificate-oidc-issuer 'https://token.actions.githubusercontent.com' \
  ghcr.io/mitto98/homelab-proxy-manager@sha256:<digest>

docker run ghcr.io/mitto98/homelab-proxy-manager@sha256:<digest>
```

`cosign verify` with a tag also works but resolves the tag at that moment, so it
only vouches for what the tag points to now. The same
`--certificate-identity-regexp` variant as above is accepted.

## What this does not cover

- GPG signatures for `.deb` and `.rpm` packages and a hosted package repository are
  deferred; the packages are verified through `checksums.txt`.
- Verification needs network access to the Sigstore public-good infrastructure
  (cosign downloads its trusted root there). For an offline machine, fetch the root
  once with `cosign initialize` and pass `--trusted-root` to `verify-blob`.

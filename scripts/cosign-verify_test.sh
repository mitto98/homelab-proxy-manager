#!/usr/bin/env bash
# Checks the cosign flags the release signing (slice [7.5]) relies on, with a
# throwaway KEY instead of the workflow's OIDC identity: keyless signing needs
# Fulcio and tuf-repo-cdn.sigstore.dev, which this test must not depend on. What
# it proves is the flag shapes and the failure behaviour, not the keyless identity.
#
#   scripts/cosign-verify_test.sh                        (skips when cosign is missing)
#   HPM_REQUIRE_COSIGN=1 scripts/cosign-verify_test.sh   (missing cosign is a failure)
#
# Written for cosign v3 (the cosign-installer default, v3.1.4), where sign-blob
# requires --bundle and the new bundle format is the only one.
set -euo pipefail
cd "$(dirname "$0")/.."

if ! command -v cosign >/dev/null 2>&1; then
  if [ "${HPM_REQUIRE_COSIGN:-}" = 1 ]; then echo "cosign-verify_test: cosign not found" >&2; exit 1; fi
  echo "cosign-verify_test: cosign not found, skipped"
  exit 0
fi

fail=0
check() { echo "FAIL: $*" >&2; fail=1; }

# 1. The signs block in .goreleaser.yaml still has the shape this test copies.
for want in 'cmd: cosign' 'signature: "${artifact}.sigstore.json"' '- sign-blob' \
  '- "--bundle=${signature}"' '- "${artifact}"' '- "--yes"' 'artifacts: checksum'; do
  grep -qF -- "$want" .goreleaser.yaml || check ".goreleaser.yaml lacks: $want"
done

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
export COSIGN_PASSWORD=test
cosign generate-key-pair >/dev/null 2>&1
printf 'abc  homelab-proxy-manager_1.2.3_linux_amd64.tar.gz\n' > checksums.txt

# 2. Sign with the arguments of the signs block (plus the key and the offline
#    switches that stand in for the OIDC flow), then verify with --bundle.
signature=checksums.txt.sigstore.json
cosign sign-blob "--bundle=$signature" checksums.txt --yes \
  --key cosign.key --use-signing-config=false --tlog-upload=false >/dev/null 2>&1 \
  || check "sign-blob with the signs-block arguments failed"
[ -s "$signature" ] || check "sign-blob wrote no bundle to $signature"
grep -q 'application/vnd.dev.sigstore.bundle' "$signature" || check "$signature is not a Sigstore bundle"
cosign verify-blob --key cosign.pub --bundle "$signature" --insecure-ignore-tlog checksums.txt >/dev/null 2>&1 \
  || check "verify-blob --bundle rejected a good signature"

# 3. A changed checksums file must not verify.
cp checksums.txt good.txt
echo 'def  evil.tar.gz' >> checksums.txt
if cosign verify-blob --key cosign.pub --bundle "$signature" --insecure-ignore-tlog checksums.txt >/dev/null 2>&1; then
  check "verify-blob accepted a modified checksums.txt"
fi
cp good.txt checksums.txt

# 4. Without --bundle, cosign v3 refuses to sign (why the block passes it).
if cosign sign-blob checksums.txt --yes --key cosign.key --tlog-upload=false >/dev/null 2>&1; then
  check "sign-blob without --bundle succeeded; the --bundle comment in .goreleaser.yaml is stale"
fi

# 5. Keyless verification needs an identity: without one cosign refuses before it
#    looks at the bundle (docs/verifying-releases.md).
out="$(cosign verify-blob --bundle "$signature" checksums.txt 2>&1 || true)"
case "$out" in
  *"--certificate-identity"*) ;;
  *) check "keyless verify-blob without an identity did not name --certificate-identity: $out" ;;
esac

# 6. The documented keyless flags are accepted. The verification itself cannot
#    pass here (the bundle is key mode, and the trusted root comes from the
#    network), so only a usage error counts as a failure.
id='https://github.com/mitto98/homelab-proxy-manager/.github/workflows/release.yml@refs/tags/v1.2.3'
iss='https://token.actions.githubusercontent.com'
re='^https://github.com/mitto98/homelab-proxy-manager/\.github/workflows/release\.yml@refs/tags/v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'
for idflag in "--certificate-identity=$id" "--certificate-identity-regexp=$re"; do
  out="$(cosign verify-blob "$idflag" --certificate-oidc-issuer "$iss" --bundle "$signature" checksums.txt 2>&1 || true)"
  case "$out" in
    *"unknown flag"*|*"is required"*|*"invalid argument"*|*"Usage:"*) check "keyless flags rejected ($idflag): $out" ;;
  esac
done

if [ "$fail" = 0 ]; then echo "cosign-verify_test: ok"; fi
exit "$fail"

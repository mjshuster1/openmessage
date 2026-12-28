#!/bin/sh
# Builds the files a VM installs from and publishes them as a GitHub release.
#
#   cloud/vm/release-vm.sh <tag> [owner/repo]     (default repo: mjshuster1/openmessage)
#
# VMs wait a few days before taking a release (om-update.sh). For a fix that
# can't wait, OM_URGENT=1 titles it "(urgent)" and they take it at their next
# daily check.
#
# Assets: openmessage-linux-amd64.tar.gz, openmessage-linux-arm64.tar.gz
# (the binary, same layout as .github/workflows/release.yml),
# openmessage-vm.tar.gz (this folder's units and scripts, under vm/), the
# client Reconnect app (om-reconnect-mac.zip, om-reconnect-windows.exe) and
# SHA256SUMS. startup.sh downloads these and checks them against SHA256SUMS.
#
# Normally .github/workflows/release-vm.yml runs this when cloud/vm/RELEASE
# changes. It also runs by hand, with go, gh (signed in) and a clean tree.
# The Reconnect app is copied from the latest release while its source is
# unchanged; only a changed app needs a Mac (lipo, codesign).
# OM_BUILD_ONLY=1 builds and checks everything but publishes nothing.
set -eu

TAG=${1:?usage: release-vm.sh <tag> [owner/repo]}
REPO=${2:-mjshuster1/openmessage}
ROOT=$(git -C "$(dirname "$0")" rev-parse --show-toplevel)
cd "$ROOT"

if [ -n "$(git status --porcelain --untracked-files=no)" ]; then
  echo "Commit or stash changes first: the release must match a pushed commit." >&2
  exit 1
fi
COMMIT=$(git rev-parse HEAD)
if ! git branch -r --contains "$COMMIT" | grep -q .; then
  echo "HEAD $COMMIT isn't on any remote branch; push it first." >&2
  exit 1
fi

OUT=$(mktemp -d)
trap 'rm -rf "$OUT"' EXIT
for arch in amd64 arm64; do
  mkdir -p "$OUT/$arch"
  GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=$arch \
    go build -trimpath -ldflags "-s -w -X main.version=$TAG" -o "$OUT/$arch/openmessage" .
  tar -C "$OUT/$arch" -czf "$OUT/openmessage-linux-$arch.tar.gz" openmessage
done
# Tracked files only, so a stray binary or cookie file in cloud/vm never ships.
git archive --format=tar --prefix=vm/ HEAD:cloud/vm | gzip -n > "$OUT/openmessage-vm.tar.gz"
# The client's Reconnect app (the Reconnect page links to these by name).
LAST=$(gh api "repos/$REPO/releases/latest" --jq .tag_name)
LAST_COMMIT=$(gh api "repos/$REPO/commits/$LAST" --jq .sha)
if git diff --quiet "$LAST_COMMIT" HEAD -- cloud/reconnect-app; then
  for f in om-reconnect-mac.zip om-reconnect-windows.exe SHA256SUMS; do
    curl -fsSL --retry 3 -o "$OUT/$f" "https://github.com/$REPO/releases/download/$LAST/$f"
  done
  for f in om-reconnect-mac.zip om-reconnect-windows.exe; do
    grep -E "^[0-9a-f]{64}  $f\$" "$OUT/SHA256SUMS" > "$OUT/sums.check" || { echo "$f isn't in $LAST's SHA256SUMS" >&2; exit 1; }
    (cd "$OUT" && shasum -a 256 -c sums.check)
  done
  echo "Reconnect app: unchanged, copied from $LAST"
elif command -v lipo >/dev/null && command -v codesign >/dev/null; then
  "$ROOT/cloud/reconnect-app/build.sh" "$OUT" "$TAG"
else
  echo "The Reconnect app changed since $LAST, so this release has to be built on a Mac." >&2
  exit 1
fi
(cd "$OUT" && shasum -a 256 openmessage-linux-amd64.tar.gz openmessage-linux-arm64.tar.gz openmessage-vm.tar.gz \
  om-reconnect-mac.zip om-reconnect-windows.exe > SHA256SUMS)
cat "$OUT/SHA256SUMS"
if [ -n "${OM_BUILD_ONLY:-}" ]; then echo "Built and checked $TAG; published nothing."; exit 0; fi

gh release create "$TAG" --repo "$REPO" --target "$COMMIT" \
  --title "OpenMessage $TAG (VM)${OM_URGENT:+ (urgent)}" \
  --notes "Linux binaries and VM files built from $COMMIT for cloud/vm/create-vm.sh. Built with cloud/vm/release-vm.sh." \
  "$OUT/openmessage-linux-amd64.tar.gz" "$OUT/openmessage-linux-arm64.tar.gz" \
  "$OUT/openmessage-vm.tar.gz" "$OUT/om-reconnect-mac.zip" "$OUT/om-reconnect-windows.exe" "$OUT/SHA256SUMS"
echo "Released $TAG on $REPO. Create a VM with: cloud/vm/create-vm.sh --release $TAG"

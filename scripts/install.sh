#!/bin/sh
set -eu

repo='joshknutson/TriageDeck'
release_json=$(curl --fail --silent --show-error --location --retry 2 \
    -H 'Accept: application/vnd.github+json' \
    -H 'User-Agent: TriageDeck-installer' \
    "https://api.github.com/repos/$repo/releases/latest")
tag=$(printf '%s\n' "$release_json" |
    sed -n 's/.*"tag_name":[[:space:]]*"\([^"]*\)".*/\1/p' |
    sed -n '1p')
if [ -z "$tag" ]; then
    printf '%s\n' 'Unable to determine the latest TriageDeck release tag.' >&2
    exit 1
fi
case "$tag" in
    *[!A-Za-z0-9._+-]*)
        printf '%s\n' "Unsupported release tag: $tag" >&2
        exit 1
        ;;
esac
version=${tag#v}

system=$(uname -s)
case "$system" in
    Darwin) os='darwin' ;;
    Linux) os='linux' ;;
    *)
        printf '%s\n' "Unsupported operating system: $system" >&2
        exit 1
        ;;
esac

machine=$(uname -m)
case "$machine" in
    x86_64|amd64) arch='amd64' ;;
    aarch64|arm64) arch='arm64' ;;
    *)
        printf '%s\n' "Unsupported architecture: $machine" >&2
        exit 1
        ;;
esac

asset="triagedeck_${version}_${os}_${arch}.tar.gz"
url="https://github.com/$repo/releases/download/$tag/$asset"
tmpdir=$(mktemp -d "${TMPDIR:-/tmp}/triagedeck-install.XXXXXX")
trap 'rm -rf "$tmpdir"' EXIT
trap 'exit 1' HUP INT TERM
if ! curl --fail --silent --show-error --location --retry 2 "$url" -o "$tmpdir/$asset"; then
    printf '%s\n' "Unable to download TriageDeck release asset: $asset" >&2
    exit 1
fi
if ! tar -xzf "$tmpdir/$asset" -C "$tmpdir"; then
    printf '%s\n' "Unable to extract TriageDeck release asset: $asset" >&2
    exit 1
fi

binary=$(find "$tmpdir" -type f -name triagedeck -print | sed -n '1p')
if [ -z "$binary" ]; then
    printf '%s\n' 'The downloaded archive does not contain the triagedeck executable.' >&2
    exit 1
fi
install_dir=${TRIAGEDECK_INSTALL_DIR:-"$HOME/.local/bin"}
mkdir -p "$install_dir"
install -m 755 "$binary" "$install_dir/triagedeck"
printf 'TriageDeck %s installed to %s/triagedeck\n' "$tag" "$install_dir"
case ":${PATH:-}:" in
    *":$install_dir:"*) ;;
    *) printf 'Add %s to your PATH to run triagedeck from any directory.\n' "$install_dir" ;;
esac

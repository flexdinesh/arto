#!/bin/sh
set -eu

usage() {
    cat <<'USAGE'
Install Arto for this OS user.

Usage: install.sh [--headless] [--version X.Y.Z | --from DIR]

Desktop is the default on a fresh install. Reinstalls keep the installed mode.
  --headless     Install the CLI and local service without desktop dependencies
  --no-skills    Deprecated; no effect (the installer installs no skills)
  --version      Install a specific stable release
  --from         Use a trusted local stable release directory

After installing, use arto update and arto uninstall.
USAGE
}

die() { printf 'arto: %s\n' "$*" >&2; exit 1; }

from='' version='' headless='' no_skills=''
while [ "$#" -gt 0 ]; do
    case "$1" in
        -h|--help) usage; exit 0 ;;
        --headless) headless=yes ;;
        --no-skills) no_skills=yes ;;
        --version|--from)
            [ "$#" -ge 2 ] && [ -n "$2" ] || die "$1 requires a value"
            case "$1" in
                --version) version=$2 ;;
                --from) from=$2 ;;
            esac
            shift ;;
        *) usage >&2; die "unknown option $1" ;;
    esac
    shift
done
[ -z "$from" ] || [ -z "$version" ] || die "choose --from or --version"
[ "$(id -u)" != 0 ] || die "Run the Arto installer as your regular user."

case "$(uname -s)" in
    Linux) platform=linux ;;
    Darwin) platform=darwin ;;
    *) die "Arto supports Linux and macOS." ;;
esac
case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) die "Arto supports x86-64 and ARM64." ;;
esac
if command -v sha256sum >/dev/null 2>&1; then
    sha() { sha256sum < "$1" | awk '{ print $1 }'; }
elif command -v shasum >/dev/null 2>&1; then
    sha() { shasum -a 256 < "$1" | awk '{ print $1 }'; }
else
    die "Install sha256sum or shasum and retry."
fi

umask 077
scratch=$(mktemp -d "${TMPDIR:-/tmp}/arto-install.XXXXXX")
trap 'rm -rf "$scratch"' EXIT
trap 'exit 1' HUP INT TERM

releases=https://github.com/flexdinesh/arto/releases
download() {
    curl --proto '=https' --proto-redir '=https' -fsSL --max-time 120 \
        --max-filesize "$2" "$releases/download/v$version/$1" -o "$scratch/$1"
}

validate_version() {
    printf '%s\n' "$1" | LC_ALL=C awk '
        /^[0-9]+\.[0-9]+\.[0-9]+$/ {
            n = split($0, parts, ".")
            for (i = 1; i <= n; i++)
                if (length(parts[i]) > 8 || parts[i] ~ /^0[0-9]/) exit 1
            valid++
        }
        END { if (NR != 1 || valid != 1) exit 1 }
    '
}

regular() { [ -f "$1" ] && [ ! -L "$1" ]; }
if [ -n "$from" ]; then
    from=$(cd -- "$from" && pwd -P) || die "release directory is unavailable"
    for file in arto-release.json checksums.txt; do
        regular "$from/$file" || die "missing regular release file $file"
        [ "$(wc -c < "$from/$file")" -lt 65536 ] || die "oversized release metadata $file"
        cp "$from/$file" "$scratch/$file"
    done
    version=$(awk -F '"' '$2 == "version" { print $4 }' "$scratch/arto-release.json")
else
    command -v curl >/dev/null 2>&1 || die "Install curl and retry."
    if [ -z "$version" ]; then
        latest=$(curl --proto '=https' --proto-redir '=https' -fsSLI \
            --max-time 30 -o /dev/null -w '%{url_effective}' "$releases/latest") ||
            die "Could not find the latest stable Arto release."
        case "$latest" in
            "$releases"/tag/v*) version=${latest##*/v} ;;
            *) die "Could not find the latest stable Arto release." ;;
        esac
    fi
    validate_version "$version" || die "expected stable version X.Y.Z"
    download arto-release.json 65536
    download checksums.txt 65536
fi
validate_version "$version" || die "expected stable version X.Y.Z"

prefix=arto-$version-$platform-$arch
archive=$prefix.tar.gz
member=$prefix/arto
if [ -n "$from" ]; then
    regular "$from/$archive" || die "release is missing the regular archive $archive"
    [ "$(wc -c < "$from/$archive")" -le 201326592 ] || die "oversized archive $archive"
    cp "$from/$archive" "$scratch/$archive"
else
    download "$archive" 201326592
fi

expected=$(awk -v archive="$archive" '
    NF == 2 && $2 == archive && length($1) == 64 && $1 !~ /[^0-9a-f]/ { checksum = $1; count++ }
    END { if (count != 1) exit 1; print checksum }
' "$scratch/checksums.txt") || die "checksums.txt does not describe $archive exactly once"

# Read the canonical release stanza before executing anything. The Go
# installer checks the entire typed manifest and selected archive again.
manifest_values=$(awk -F '"' -v archive="$archive" -v member="$member" '
    $2 == "name" { matching = $4 == archive; cli = 0; if (matching) count++ }
    matching && $2 == "size" { gsub(/[^0-9]/, "", $3); size = $3 }
    matching && $2 == "path" { cli = $4 == member }
    matching && $2 == "sha256" {
        if (cli) { exe = $4; exe_count++ }
        else if (!checksum) checksum = $4
    }
    END {
        if (count != 1 || exe_count != 1 || length(size) < 1 || length(size) > 9 ||
            length(exe) != 64 || exe ~ /[^0-9a-f]/) exit 1
        print checksum, size, exe
    }
' "$scratch/arto-release.json") || die "release manifest does not describe $archive"
read -r listed size executable_hash <<VALUES
$manifest_values
VALUES
[ "$expected" = "$listed" ] && [ "$(wc -c < "$scratch/$archive" | awk '{print $1}')" = "$size" ] &&
    [ "$(sha "$scratch/$archive")" = "$expected" ] || die "archive SHA-256 or size verification failed for $archive"

# Stream only the exact CLI member to a fresh file. Tar never writes member
# paths, permissions, links or special files to the filesystem.
(ulimit -f 262144; tar -xOzf "$scratch/$archive" -- "$member") > "$scratch/arto" ||
    die "could not extract the verified CLI from $archive"
[ "$(sha "$scratch/arto")" = "$executable_hash" ] || die "bootstrap CLI SHA-256 verification failed"
chmod 700 "$scratch/arto"

if [ -n "$from" ]; then
    set -- install --from "$from" --version "$version"
else
    set -- install --from "$scratch" --version "$version" --download
fi
[ -z "$headless" ] || set -- "$@" --headless
[ -z "$no_skills" ] || set -- "$@" --no-skills
"$scratch/arto" "$@"

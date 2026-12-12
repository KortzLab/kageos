#!/bin/sh
# Installs or updates KageOS from a GitHub release.
#
#   curl -fsSL https://github.com/KortzLab/kageos/releases/latest/download/install.sh | sh
#
# Options:
#   --version vX.Y.Z   install that release instead of the latest
#   --port N           listen on port N instead of 7443 (new installs only)
#   --host NAME        public address or domain to put in the setup link
#   --update           replace the binaries and restart, keeping settings and data
#   --dry-run          print every step without changing anything
#
# The script prints each command before running it.
set -eu

REPO=KortzLab/kageos
# The public half of the key that signs every release's checksums.txt.
RELEASE_KEY='ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMm6ajkCkRzlZNk/7rsfb54oPYZxBvktlGzymK6IMERD'
RELEASE=latest
PORT=7443
HOST=
UPDATE=false
DRY_RUN=false
# KAGEOS_BASE_URL points at another copy of the release files, for tests.
BASE_URL=${KAGEOS_BASE_URL:-}

say() { printf '%s\n' "$*"; }
fail() {
	printf 'kageos install: %s\n' "$*" >&2
	exit 1
}

# run prints a command, then runs it unless this is a dry run.
run() {
	printf '+ %s\n' "$*"
	if [ "$DRY_RUN" = false ]; then
		"$@"
	fi
}

while [ $# -gt 0 ]; do
	case $1 in
	--version)
		[ $# -ge 2 ] || fail "--version needs a value, such as v0.1.0"
		RELEASE=$2
		shift 2
		;;
	--port)
		[ $# -ge 2 ] || fail "--port needs a value"
		PORT=$2
		shift 2
		;;
	--host)
		[ $# -ge 2 ] || fail "--host needs a value, such as 203.0.113.10 or panel.example.org"
		HOST=$2
		shift 2
		;;
	--update) UPDATE=true && shift ;;
	--dry-run) DRY_RUN=true && shift ;;
	*) fail "unknown option $1" ;;
	esac
done

case $PORT in
'' | *[!0-9]*) fail "--port must be a number" ;;
esac
[ "$PORT" -ge 1 ] && [ "$PORT" -le 65535 ] || fail "--port must be between 1 and 65535"

if [ "$DRY_RUN" = false ] && [ "$(id -u)" -ne 0 ]; then
	fail "run this as root, for example: curl -fsSL ... | sudo sh"
fi

# Supported systems. Anything else is refused before changing anything, so
# a server is never left half installed. os-release defines variables such
# as VERSION, so the script's own settings use names it does not.
[ -r /etc/os-release ] || fail "cannot read /etc/os-release to tell which Linux this is"
# shellcheck disable=SC1091 # provided by the system
. /etc/os-release
major=${VERSION_ID%%.*}
case ${ID:-} in
ubuntu) [ "${major:-0}" -ge 22 ] || fail "Ubuntu ${VERSION_ID:-} is not supported; use 22.04 or later" ;;
debian) [ "${major:-0}" -ge 12 ] || fail "Debian ${VERSION_ID:-} is not supported; use 12 or later" ;;
fedora) [ "${major:-0}" -ge 44 ] || fail "Fedora ${VERSION_ID:-} is not supported; use one of the two current releases" ;;
rocky | almalinux) [ "${major:-0}" -ge 9 ] || fail "${NAME:-$ID} ${VERSION_ID:-} is not supported; use 9 or later" ;;
arch) ;;
*) fail "${PRETTY_NAME:-this system} is not supported. KageOS runs on Ubuntu 22.04+, Debian 12+, Fedora, Rocky Linux 9+, AlmaLinux 9+ and Arch Linux." ;;
esac

case $(uname -m) in
x86_64 | amd64) ARCH=amd64 ;;
aarch64 | arm64) ARCH=arm64 ;;
*) fail "the $(uname -m) processor architecture is not supported; KageOS runs on x86_64 and arm64" ;;
esac

if [ "$DRY_RUN" = false ] && [ ! -d /run/systemd/system ]; then
	fail "systemd is not running; KageOS needs it to run as a service"
fi
for tool in curl tar sha256sum; do
	command -v "$tool" >/dev/null 2>&1 || fail "$tool is needed; install it first"
done
command -v ssh-keygen >/dev/null 2>&1 ||
	fail "ssh-keygen is needed to check the release signature; install openssh-client (Debian, Ubuntu) or openssh (Fedora, Rocky, Alma, Arch)"

if [ -z "$BASE_URL" ]; then
	if [ "$RELEASE" = latest ]; then
		BASE_URL="https://github.com/$REPO/releases/latest/download"
	else
		BASE_URL="https://github.com/$REPO/releases/download/$RELEASE"
	fi
fi
ARCHIVE="kageos_linux_$ARCH.tar.gz"

say "Installing KageOS ($RELEASE) for ${PRETTY_NAME:-$ID} on $ARCH."
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT

# Downloads are made and checked even in a dry run: that changes nothing on
# the system, and shows whether the release can be installed.
say "Downloading $ARCHIVE, checksums.txt and its signature from $BASE_URL"
curl -fsSL -o "$WORK/$ARCHIVE" "$BASE_URL/$ARCHIVE" || fail "could not download $BASE_URL/$ARCHIVE"
for f in checksums.txt checksums.txt.sig; do
	curl -fsSL -o "$WORK/$f" "$BASE_URL/$f" || fail "could not download $BASE_URL/$f"
done

say "Checking the signature of checksums.txt"
[ -n "$RELEASE_KEY" ] || fail "this copy of the installer has no release key; download it from a release"
printf 'kageos-release namespaces="kageos-release" %s\n' "$RELEASE_KEY" >"$WORK/allowed_signers"
ssh-keygen -Y verify -f "$WORK/allowed_signers" -I kageos-release -n kageos-release \
	-s "$WORK/checksums.txt.sig" <"$WORK/checksums.txt" >/dev/null 2>&1 ||
	fail "checksums.txt is not signed by the KageOS release key; nothing was installed"

say "Checking the download against checksums.txt"
# Lines are "<sha256>  <name>"; a "*" before the name marks binary mode.
want=$(awk -v f="$ARCHIVE" '$2 == f || $2 == "*" f { print $1 }' "$WORK/checksums.txt")
got=$(sha256sum "$WORK/$ARCHIVE" | cut -d' ' -f1)
[ -n "$want" ] || fail "checksums.txt does not list $ARCHIVE"
[ "$want" = "$got" ] || fail "$ARCHIVE does not match its checksum; nothing was installed"
tar -xzf "$WORK/$ARCHIVE" -C "$WORK"
for f in kaged kage kaged.service; do
	[ -f "$WORK/$f" ] || fail "the release archive has no $f"
done

if [ "$UPDATE" = true ]; then
	[ -x /usr/local/bin/kaged ] || [ "$DRY_RUN" = true ] || fail "KageOS is not installed; run without --update"
	# The binaries must be executable by every user: kaged starts itself as
	# each panel account's Linux user for file operations.
	run install -m 0755 "$WORK/kaged" "$WORK/kage" /usr/local/bin/
	run install -m 0644 "$WORK/kaged.service" /etc/systemd/system/kaged.service
	run systemctl daemon-reload
	run systemctl restart kaged
	say "KageOS is updated to $(/usr/local/bin/kage version 2>/dev/null | cut -d" " -f2)."
	exit 0
fi

[ ! -e /usr/local/bin/kaged ] || [ "$DRY_RUN" = true ] || fail "KageOS is already installed; use --update to update it"

run install -m 0755 "$WORK/kaged" "$WORK/kage" /usr/local/bin/
run install -d -m 0700 /etc/kageos /var/lib/kageos
if [ "$DRY_RUN" = true ] || [ ! -e /etc/kageos/kageos.toml ]; then
	say "+ write /etc/kageos/kageos.toml (mode 0600) listening on port $PORT"
	if [ "$DRY_RUN" = false ]; then
		umask 077
		cat >/etc/kageos/kageos.toml <<CONFIG
# KageOS configuration. See https://github.com/KortzLab/kageos for every option.
listen = "0.0.0.0:$PORT"
data_dir = "/var/lib/kageos"
CONFIG
	fi
fi
run install -m 0644 "$WORK/kaged.service" /etc/systemd/system/kaged.service
run systemctl daemon-reload
run systemctl enable --now kaged

if [ "$DRY_RUN" = true ]; then
	say "Dry run finished: nothing was changed."
	exit 0
fi

say "Waiting for kaged to answer"
i=0
until curl -fsk "https://127.0.0.1:$PORT/api/health" >/dev/null 2>&1; do
	i=$((i + 1))
	[ "$i" -lt 30 ] || fail "kaged did not start; see journalctl -u kaged"
	sleep 1
done

# kage writes a note to stderr when it could only find a private address.
if [ -n "$HOST" ]; then
	LINK=$(/usr/local/bin/kage setup-link -host "$HOST" 2>"$WORK/note")
else
	LINK=$(/usr/local/bin/kage setup-link 2>"$WORK/note")
fi
NOTE=
if [ -s "$WORK/note" ]; then
	NOTE="
$(cat "$WORK/note")
"
fi
cat <<DONE

KageOS is running.

Open this link to create the first account. It works once and expires in
24 hours; run "kage setup-link" for a new one:

  $LINK
$NOTE
The certificate is self-signed until you set a domain, so the browser will
warn once. Allow TCP port $PORT in any firewall in front of the server,
including your cloud provider's; this script does not change firewall rules.
DONE

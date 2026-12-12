#!/bin/sh
# Runs the installer in a dry run on every supported distribution, and on
# unsupported ones, against a release built from bin/ (make build first) and
# signed with a key made for the test. Also checks that a tampered release
# is refused. Needs Docker.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
# Inside the checkout, which Docker can mount on every host, and not under
# bin/, which the dev containers create as root.
release=$(mktemp -d "$root/.test-release.XXXXXX")
trap 'rm -rf "$release"' EXIT

cp "$root/bin/kaged" "$root/bin/kage" "$root/packaging/systemd/kaged.service" "$release/"
(cd "$release" && tar -czf kageos_linux_amd64.tar.gz kaged kage kaged.service && sha256sum kageos_linux_amd64.tar.gz >checksums.txt)
ssh-keygen -q -t ed25519 -N '' -C test -f "$release/key"
ssh-keygen -Y sign -q -n kageos-release -f "$release/key" "$release/checksums.txt"
# The installer under test, trusting the test key instead of the real one.
sed "s|^RELEASE_KEY=.*|RELEASE_KEY='$(cut -d' ' -f1,2 "$release/key.pub")'|" "$root/scripts/install.sh" >"$release/install.sh"

check() {
	image=$1
	want=$2
	printf '%s: ' "$image"
	out=$(docker run --rm --platform linux/amd64 \
		-v "$release:/release:ro" -e "KAGEOS_BASE_URL=file:///${3:-release}" \
		"$image" sh -c '
			if ! command -v curl >/dev/null || ! command -v ssh-keygen >/dev/null; then
				if command -v apt-get >/dev/null; then apt-get update -qq && apt-get install -qq -y curl openssh-client
				elif command -v dnf >/dev/null; then dnf install -q -y openssh
				elif command -v pacman >/dev/null; then pacman -Sy --noconfirm openssh
				fi
			fi >/dev/null 2>&1
			sh /release/install.sh --dry-run' 2>&1) && status=0 || status=$?
	if printf '%s' "$out" | grep -q "$want"; then
		echo ok
	else
		echo "FAILED (exit $status), expected: $want"
		printf '%s\n' "$out" | tail -20
		return 1
	fi
}

failed=0
for image in ubuntu:24.04 ubuntu:22.04 debian:12 fedora:latest rockylinux/rockylinux:9 archlinux:latest; do
	check "$image" "Dry run finished: nothing was changed." || failed=1
done
check ubuntu:20.04 "Ubuntu 20.04 is not supported" || failed=1
check alpine:latest "is not supported. KageOS runs on" || failed=1

# A release whose checksums were changed after signing.
mkdir "$release/tampered"
cp "$release/kageos_linux_amd64.tar.gz" "$release/checksums.txt.sig" "$release/tampered/"
sed 's/^./0/' "$release/checksums.txt" >"$release/tampered/checksums.txt"
check debian:12 "not signed by the KageOS release key" release/tampered || failed=1
exit "$failed"

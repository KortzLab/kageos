#!/bin/sh
# Runs the installer in a dry run on every supported distribution, and on an
# unsupported one, against a release built from bin/ (make build first).
# Needs Docker.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
# Under bin/, which git ignores and Docker can mount on every host.
release=$root/bin/test-release
rm -rf "$release"
mkdir -p "$release"
trap 'rm -rf "$release"' EXIT

cp "$root/bin/kaged" "$root/bin/kage" "$root/packaging/systemd/kaged.service" "$release/"
(cd "$release" && tar -czf kageos_linux_amd64.tar.gz kaged kage kaged.service && sha256sum kageos_linux_amd64.tar.gz >checksums.txt)

check() {
	image=$1
	want=$2
	printf '%s: ' "$image"
	out=$(docker run --rm --platform linux/amd64 \
		-v "$release:/release:ro" -v "$root/scripts:/scripts:ro" -e KAGEOS_BASE_URL=file:///release \
		"$image" sh -c '
			command -v curl >/dev/null || { apt-get update -qq && apt-get install -qq -y curl; } >/dev/null 2>&1
			sh /scripts/install.sh --dry-run' 2>&1) && status=0 || status=$?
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
exit "$failed"

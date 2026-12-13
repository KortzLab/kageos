#!/bin/sh
# Runs the tests that change a real system (installing packages, driving
# systemd) inside throwaway containers of each supported distribution.
# Needs Docker; builds the test binaries with the dev container.
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
out=$(mktemp -d "$root/.test-distros.XXXXXX")
trap 'rm -rf "$out"' EXIT

dir=$(basename "$out")
cd "$root"
docker compose -f compose.dev.yaml run --rm check sh -c \
	"CGO_ENABLED=0 go test -c -o /src/$dir/packages.test ./internal/packages &&
	 CGO_ENABLED=0 go test -c -o /src/$dir/services.test ./internal/services &&
	 CGO_ENABLED=0 go test -c -o /src/$dir/docker.test ./internal/docker &&
	 CGO_ENABLED=0 go test -c -o /src/$dir/compose.test ./internal/compose &&
	 CGO_ENABLED=0 go test -c -o /src/$dir/sites.test ./internal/sites &&
	 CGO_ENABLED=0 go test -c -o /src/$dir/deploys.test ./internal/deploys &&
	 CGO_ENABLED=0 go test -c -o /src/$dir/databases.test ./internal/databases &&
	 CGO_ENABLED=0 go test -c -o /src/$dir/backups.test ./internal/backups" >/dev/null

failed=0
run() {
	image=$1
	prepare=$2
	printf 'packages on %s: ' "$image"
	if result=$(docker run --rm -e KAGEOS_DISTRO_TEST=1 -v "$out:/t:ro" "$image" sh -c \
		"$prepare >/dev/null 2>&1; /t/packages.test -test.run TestDistro -test.v" 2>&1); then
		printf '%s\n' "$result" | grep -E 'package manager|installed tree' | sed 's/^ *[a-z_]*\.go:[0-9]*: //' | tr '\n' ' '
		echo ok
	else
		echo FAILED
		printf '%s\n' "$result" | tail -20
		failed=1
	fi
}
run debian:12 true
run ubuntu:24.04 true
run fedora:latest true
# A real Arch server has synced package databases.
run archlinux:latest 'pacman -Sy --noconfirm'

# systemd needs to be the container's init: build a small image that boots
# it, start it privileged, and run the test inside.
systemd() {
	base=$1
	install=$2
	printf 'services on %s: ' "$base"
	image="kageos-systemd-$(echo "$base" | tr ':/' '--')"
	printf 'FROM %s\nRUN %s\nSTOPSIGNAL SIGRTMIN+3\nCMD ["/sbin/init"]\n' "$base" "$install" |
		docker build -q -t "$image" - >/dev/null
	name="$image-$$"
	docker run -d --name "$name" --privileged --cgroupns=host -e KAGEOS_DISTRO_TEST=1 -v "$out:/t:ro" "$image" >/dev/null
	sleep 5
	if result=$(docker exec -e KAGEOS_DISTRO_TEST=1 "$name" /t/services.test -test.run TestSystemd -test.v 2>&1); then
		printf '%s\n' "$result" | grep -c ': active\|: inactive\|enabled\|disabled' | sed 's/$/ steps checked/' | tr '\n' ' '
		echo ok
	else
		echo FAILED
		printf '%s\n' "$result" | tail -20
		failed=1
	fi
	docker rm -f "$name" >/dev/null
}
systemd debian:12 'apt-get update -qq && apt-get install -qq -y --no-install-recommends systemd systemd-sysv dbus >/dev/null'
systemd fedora:latest 'dnf install -q -y systemd dbus-broker >/dev/null && dnf clean all >/dev/null'

# The Docker client against this machine's own Docker, through its socket.
printf 'docker engine: '
if result=$(docker run --rm -e KAGEOS_DOCKER_TEST=1 -v /var/run/docker.sock:/var/run/docker.sock -v "$out:/t:ro" \
	alpine:3.21 /t/docker.test -test.run TestEngine -test.v 2>&1); then
	printf '%s\n' "$result" | grep -E 'docker [0-9]|stats:' | sed 's/^ *[a-z_]*\.go:[0-9]*: //' | tr '\n' ' '
	echo ok
else
	echo FAILED
	printf '%s\n' "$result" | tail -20
	failed=1
fi

# Every catalogue app validated, and one installed with the real docker
# compose. The catalogue is the sibling kageos-catalogue checkout, or
# KAGEOS_CATALOGUE_DIR.
catalogue=${KAGEOS_CATALOGUE_DIR:-$root/../kageos-catalogue}
if [ -f "$catalogue/catalogue.json" ]; then
	printf 'catalogue with docker compose: '
	if result=$(docker run --rm -e KAGEOS_CATALOGUE_DIR=/catalogue -v /var/run/docker.sock:/var/run/docker.sock \
		-v "$out:/t:ro" -v "$(cd "$catalogue" && pwd):/catalogue:ro" docker:cli /t/compose.test -test.run TestCatalogueWithDocker -test.v 2>&1); then
		printf '%s\n' "$result" | grep -E 'installed redis' | sed 's/^ *[a-z_]*\.go:[0-9]*: //' | tr '\n' ' '
		echo ok
	else
		echo FAILED
		printf '%s\n' "$result" | tail -25
		failed=1
	fi
else
	echo "catalogue with docker compose: skipped, no catalogue checkout at $catalogue"
fi

# Sites through the real nginx, with a certificate from Pebble, Let's
# Encrypt's ACME test server. Pebble accepts any challenge here, since it
# cannot reach the test container by name; the test checks the challenge
# folder over HTTP itself.
printf 'sites with nginx and ACME: '
network="kageos-acme-$$"
docker network create "$network" >/dev/null
docker run -d --name "pebble-$$" --network "$network" --network-alias pebble -e PEBBLE_VA_ALWAYS_VALID=1 \
	ghcr.io/letsencrypt/pebble:latest >/dev/null
image="kageos-systemd-debian-12"
printf 'FROM debian:12\nRUN apt-get update -qq && apt-get install -qq -y --no-install-recommends systemd systemd-sysv dbus nginx curl ca-certificates >/dev/null\nSTOPSIGNAL SIGRTMIN+3\nCMD ["/sbin/init"]\n' |
	docker build -q -t "$image-nginx" - >/dev/null
docker run -d --name "nginx-$$" --network "$network" --privileged --cgroupns=host -v "$out:/t:ro" "$image-nginx" >/dev/null
sleep 6
# Pebble's certificate is signed by its own test CA, which lego trusts here.
docker exec "nginx-$$" sh -c 'curl -fsS https://raw.githubusercontent.com/letsencrypt/pebble/main/test/certs/pebble.minica.pem -o /tmp/pebble.pem'
if result=$(docker exec -e KAGEOS_ACME_TEST=https://pebble:14000/dir -e LEGO_CA_CERTIFICATES=/tmp/pebble.pem "nginx-$$" \
	/t/sites.test -test.run TestNginxAndACME -test.v 2>&1); then
	printf '%s\n' "$result" | grep -E 'certificate issued' | sed 's/^ *[a-z_]*\.go:[0-9]*: //' | tr '\n' ' '
	echo ok
else
	echo FAILED
	printf '%s\n' "$result" | tail -25
	failed=1
fi
docker rm -f "nginx-$$" "pebble-$$" >/dev/null
docker network rm "$network" >/dev/null

# Deploying a real repository as a systemd service, run as its own user.
printf 'deploy as a service: '
printf 'FROM debian:12\nRUN apt-get update -qq && apt-get install -qq -y --no-install-recommends systemd systemd-sysv dbus git python3 procps ca-certificates >/dev/null && useradd --create-home appuser\nSTOPSIGNAL SIGRTMIN+3\nCMD ["/sbin/init"]\n' |
	docker build -q -t kageos-systemd-debian-12-deploy - >/dev/null
docker run -d --name "deploy-$$" --privileged --cgroupns=host -v "$out:/t:ro" kageos-systemd-debian-12-deploy >/dev/null
sleep 6
if result=$(docker exec -e KAGEOS_DEPLOY_TEST=appuser "deploy-$$" /t/deploys.test -test.run TestDeploy -test.v 2>&1); then
	printf '%s\n' "$result" | grep -E 'deployed commit' | sed 's/^ *[a-z_]*\.go:[0-9]*: //' | tr '\n' ' '
	echo ok
else
	echo FAILED
	printf '%s\n' "$result" | tail -25
	failed=1
fi
docker rm -f "deploy-$$" >/dev/null

# Installing Docker Engine from Docker's repositories, in a container that
# boots systemd so the service can start.
install_docker() {
	base=$1
	install=$2
	printf 'docker install on %s: ' "$base"
	image="kageos-systemd-$(echo "$base" | tr ':/' '--')"
	printf 'FROM %s\nRUN %s\nSTOPSIGNAL SIGRTMIN+3\nCMD ["/sbin/init"]\n' "$base" "$install" |
		docker build -q -t "$image" - >/dev/null
	name="$image-docker-$$"
	docker run -d --name "$name" --privileged --cgroupns=host -v "$out:/t:ro" "$image" >/dev/null
	sleep 5
	if result=$(docker exec -e KAGEOS_DOCKER_INSTALL_TEST=1 "$name" /t/docker.test -test.run TestInstall -test.v 2>&1); then
		printf '%s\n' "$result" | grep -E 'installed docker' | sed 's/^ *[a-z_]*\.go:[0-9]*: //' | tr '\n' ' '
		echo ok
	else
		echo FAILED
		printf '%s\n' "$result" | tail -25
		failed=1
	fi
	docker rm -f "$name" >/dev/null
}
install_docker debian:12 'apt-get update -qq && apt-get install -qq -y --no-install-recommends systemd systemd-sysv dbus ca-certificates >/dev/null'
install_docker fedora:latest 'dnf install -q -y systemd dbus-broker >/dev/null && dnf clean all >/dev/null'

# Installing MariaDB and PostgreSQL and managing them, in the images the
# Docker install built.
install_databases() {
	base=$1
	printf 'databases on %s: ' "$base"
	image="kageos-systemd-$(echo "$base" | tr ':/' '--')"
	name="$image-databases-$$"
	docker run -d --name "$name" --privileged --cgroupns=host -v "$out:/t:ro" "$image" >/dev/null
	sleep 5
	if result=$(docker exec -e KAGEOS_DATABASES_TEST=1 "$name" /t/databases.test -test.run TestServers -test.v 2>&1); then
		printf '%s\n' "$result" | grep -E ': (mariadb|postgresql): ' | sed 's/^ *[a-z_]*\.go:[0-9]*: [a-z]*: //; s/ for .*//; s/ (\([A-Za-z]*\).*/ \1/' | tr '\n' ' '
		echo ok
	else
		echo FAILED
		printf '%s\n' "$result" | tail -25
		failed=1
	fi
	docker rm -f "$name" >/dev/null
}
install_databases debian:12
install_databases fedora:latest

# Backing up with restic to a folder and over SFTP to this machine, and
# restoring. Debian 12 has the oldest restic of the supported systems.
printf 'backups with restic: '
printf 'FROM debian:12\nRUN apt-get update -qq && apt-get install -qq -y --no-install-recommends systemd systemd-sysv dbus restic openssh-server openssh-client ca-certificates >/dev/null && useradd --create-home --shell /bin/sh backupuser\nSTOPSIGNAL SIGRTMIN+3\nCMD ["/sbin/init"]\n' |
	docker build -q -t kageos-systemd-debian-12-backup - >/dev/null
docker run -d --name "backup-$$" --privileged --cgroupns=host -v "$out:/t:ro" kageos-systemd-debian-12-backup >/dev/null
sleep 6
if result=$(docker exec -e KAGEOS_BACKUP_TEST=1 -e KAGEOS_BACKUP_SFTP_USER=backupuser "backup-$$" /t/backups.test -test.run TestRestic -test.v 2>&1); then
	printf '%s\n' "$result" | grep -E 'restic [0-9]' | sed 's/^ *[a-z_]*\.go:[0-9]*: //; s/ compiled.*//' | tr '\n' ' '
	echo ok
else
	echo FAILED
	printf '%s\n' "$result" | tail -25
	failed=1
fi
docker rm -f "backup-$$" >/dev/null
exit "$failed"

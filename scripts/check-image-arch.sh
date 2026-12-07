#!/bin/bash
# Fails unless the Reloader binary (/manager) in IMAGE is built for each platform's architecture.
#
#   ./scripts/check-image-arch.sh IMAGE [PLATFORM...]     (default: linux/amd64 linux/arm64)
#
# The image must be available for each platform (pushed multi-arch, or loaded locally).
# It guards against a multi-arch image shipping one architecture's binary for every
# platform, as the UBI images did when their builder stage followed the build host.
set -euo pipefail

image=${1:?usage: $0 IMAGE [PLATFORM...]}
shift
platforms=("$@")
[ ${#platforms[@]} -gt 0 ] || platforms=(linux/amd64 linux/arm64)

# expected_arch prints the architecture name `file` reports for a platform's binaries.
expected_arch() {
	case "$1" in
	linux/amd64) echo "x86-64" ;;
	linux/arm64) echo "aarch64" ;;
	linux/arm | linux/arm/v7 | linux/arm/v6) echo "ARM," ;;
	linux/ppc64le) echo "64-bit PowerPC" ;;
	linux/s390x) echo "IBM S/390" ;;
	*)
		echo "unsupported platform: $1" >&2
		return 1
		;;
	esac
}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

failed=0
for platform in "${platforms[@]}"; do
	want=$(expected_arch "$platform")
	container=$(docker create --quiet --platform "$platform" "$image")
	docker cp "$container:/manager" "$tmp/manager" >/dev/null
	docker rm "$container" >/dev/null
	got=$(file -b "$tmp/manager")
	rm -f "$tmp/manager"
	if [[ "$got" == *"$want"* ]]; then
		echo "ok   $image $platform: $got"
	else
		echo "FAIL $image $platform: expected a $want binary, got: $got" >&2
		failed=1
	fi
done
exit $failed

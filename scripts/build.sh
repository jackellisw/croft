#!/usr/bin/env bash
# Builds Croft for each supported platform into dist/, with the licences of
# everything inside it. CI runs this on every change, and so does a release.
# The same commit and version always give the same files.
#
#   scripts/build.sh [VERSION]
set -euo pipefail
cd "$(dirname "$0")/.."

version=${1:-dev}
made=$(git log -1 --format=%ct)
out=dist
rm -rf "$out"
mkdir -p "$out"

(cd web && npm run build -- --outDir dist >/dev/null)

# Croft is one file, so the licences of the parts inside it travel beside it.
{
	echo "# What is inside Croft"
	echo
	echo "Croft contains Go, and the packages below."
	echo
	echo "## Go"
	echo
	cat "$(go env GOROOT)/LICENSE"
	GOOS=linux go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' ./cmd/croft |
		sort -u | while read -r path version dir; do
		found=$(find "$dir" -maxdepth 1 -type f \( -iname 'licen[cs]e*' -o -iname 'copying*' -o -iname 'notice*' \) | sort)
		if [ -z "$found" ]; then
			echo "$path has no licence file" >&2
			exit 1
		fi
		printf '\n## %s %s\n' "$path" "$version"
		while read -r file; do
			echo
			cat "$file"
		done <<<"$found"
	done
	printf '\n## Inter, the typeface\n\n'
	cat web/node_modules/@fontsource-variable/inter/LICENSE
	printf '\n## The logos of the apps\n\n'
	echo "The logos come from Dashboard Icons, under the Apache License, Version 2.0:"
	echo "https://github.com/homarr-labs/dashboard-icons"
	echo
	echo "They are the trademarks of their owners, who don't make or endorse Croft."
	echo
	cat web/dist/licences.md
} >"$out/LICENCES.md"

for arch in amd64 arm64; do
	dir="$out/croft-$arch"
	mkdir "$dir"
	CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath \
		-ldflags "-s -w -X main.version=$version" -o "$dir/croft" ./cmd/croft
	cp LICENSE "$out/LICENCES.md" "$dir/"
	tar --sort=name --mtime="@$made" --owner=0 --group=0 --numeric-owner --mode='u=rwX,go=rX' \
		-C "$dir" -cf - croft LICENSE LICENCES.md | gzip -n9 >"$out/croft-linux-$arch.tar.gz"
	rm -r "$dir"
done
rm "$out/LICENCES.md"
(cd "$out" && sha256sum ./*.tar.gz | sed 's# \./# #' >checksums.txt)
cat "$out/checksums.txt"

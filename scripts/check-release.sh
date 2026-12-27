#!/usr/bin/env bash
# Pass the directory containing exactly six archives and their manifest.
set -euo pipefail
root=$1
version=$2
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
[[ $(wc -l < "$root/sha256sums.txt") -eq 6 ]]
for system in linux darwin windows; do
  for arch in amd64 arm64; do
    name="lazydb_${version}_${system}_${arch}"
    dir="$scratch/$system-$arch"
    mkdir "$dir"
    binary=lazydb
    if [[ $system == windows ]]; then
      archive="$name.zip"
      binary=lazydb.exe
      unzip -Z1 "$root/$archive" | sort > "$scratch/contents"
    else
      archive="$name.tar.gz"
      tar -tzf "$root/$archive" | sort > "$scratch/contents"
    fi
    printf '%s\n' LICENSE README.md config.example.json "$binary" | sort | diff -u - "$scratch/contents"
    printf '%s\n' "$archive" >> "$scratch/expected"
    if [[ $system == windows ]]; then
      unzip -qq "$root/$archive" -d "$dir"
    else
      tar -xzf "$root/$archive" -C "$dir"
    fi
    for file in README.md LICENSE config.example.json; do cmp "$dir/$file" "$file"; done
    go version -m "$dir/$binary" > "$scratch/build"
    grep -Fq "GOOS=$system" "$scratch/build"
    grep -Fq "GOARCH=$arch" "$scratch/build"
    grep -Fq 'CGO_ENABLED=0' "$scratch/build"
    LC_ALL=C grep -aFq "lazydb-standalone/$version/$system-$arch/" "$dir/$binary"
    if [[ -n ${RELEASE_SHA:-} ]]; then
      grep -Fq "vcs.revision=$RELEASE_SHA" "$scratch/build"
      grep -Fq "vcs.modified=false" "$scratch/build"
    fi
    if [[ $system-$arch == "$(go env GOHOSTOS)-$(go env GOHOSTARCH)" ]]; then
      expected=$version
      # main.go uses Go's module version for development builds in a tagged checkout.
      if [[ $version == dev ]]; then
        module=$(awk '$1 == "mod" {print $3; exit}' "$scratch/build")
        if [[ -n $module && $module != "(devel)" ]]; then expected=$module; fi
      fi
      actual=$("$dir/$binary" --version)
      [[ $actual == "lazydb $expected" ]] || { echo "Expected lazydb $expected, got $actual" >&2; exit 1; }
      echo "$actual"
      "$dir/$binary" --help --json | jq -e '.commands | length>0' >/dev/null
      "$dir/$binary" --demo query 'SELECT id, total FROM orders WHERE id = 102' --json | jq -e '.rows == [["102","154.25"]] and .truncated == false' >/dev/null
    fi
  done
done
awk '{print $2}' "$root/sha256sums.txt" | sort | diff -u <(sort "$scratch/expected") -
if command -v sha256sum >/dev/null; then
  (cd "$root" && sha256sum --check sha256sums.txt)
else
  (cd "$root" && shasum -a 256 --check sha256sums.txt)
fi

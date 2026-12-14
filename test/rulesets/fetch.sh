#!/bin/sh
# Takes the public rule sets again, at the commits sources.txt names, and
# writes each file's SHA-256 there. Run it after moving a commit, look at
# what changed, and commit both. TestRuleSetsAsListed holds the files to
# their checksums. Needs curl and sha256sum or shasum.
set -eu
cd "$(dirname "$0")"
sum() {
	if command -v sha256sum >/dev/null 2>&1; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1
}
out=$(mktemp)
trap 'rm -f "$out"' EXIT
while read -r set repo commit path file rest; do
	case $set in '' | '#'*)
		echo "$set${repo:+ $repo}${commit:+ $commit}${path:+ $path}${file:+ $file}${rest:+ $rest}" >>"$out"
		continue
		;;
	esac
	mkdir -p "$(dirname "files/$set/$file")"
	curl -fsS --proto '=https' --max-filesize 4194304 -o "files/$set/$file" \
		"https://raw.githubusercontent.com/$repo/$commit/$path"
	echo "$set $repo $commit $path $file $(sum "files/$set/$file")" >>"$out"
done <sources.txt
cp "$out" sources.txt

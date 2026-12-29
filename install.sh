#!/bin/sh
# Installs the newest uhoh, without sudo.
#
#   UHOH_VERSION=v0.1.0   installs that version
#   UHOH_DIR=/some/folder puts it there instead of in ~/.local/bin
set -eu

main() {
	releases=${UHOH_URL:-https://github.com/Mohamedaslam227/uhoh/releases}
	dir=${UHOH_DIR:-$HOME/.local/bin}
	if [ -n "${UHOH_VERSION:-}" ]; then
		from=$releases/download/$UHOH_VERSION
	else
		from=$releases/latest/download
	fi

	case $(uname -s) in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) fail "uhoh works on Linux and Mac, not on $(uname -s)" ;;
	esac
	case $(uname -m) in
	x86_64 | amd64) arch=amd64 ;;
	arm64 | aarch64) arch=arm64 ;;
	*) fail "there is no download for $(uname -m)" ;;
	esac
	file=uhoh_${os}_$arch.tar.gz

	temp=$(mktemp -d)
	trap 'rm -rf "$temp"' EXIT
	echo "Downloading $file"
	curl -fsSL -o "$temp/$file" "$from/$file" || fail "could not download $from/$file"
	curl -fsSL -o "$temp/checksums.txt" "$from/checksums.txt" || fail "could not download the checksums"

	want=$(awk -v file="$file" '$2 == file { print $1 }' "$temp/checksums.txt")
	if command -v sha256sum >/dev/null; then
		got=$(sha256sum "$temp/$file")
	else
		got=$(shasum -a 256 "$temp/$file")
	fi
	[ -n "$want" ] && [ "${got%% *}" = "$want" ] || fail "the download is damaged, so nothing was installed"

	tar -xzf "$temp/$file" -C "$temp" uhoh
	mkdir -p "$dir"
	mv "$temp/uhoh" "$dir/uhoh.new"
	mv "$dir/uhoh.new" "$dir/uhoh" # at once, also when uhoh is running
	echo "Installed $("$dir/uhoh" -version) in $dir"
	case ":$PATH:" in
	*":$dir:"*) echo "Try it: uhoh -demo" ;;
	*) echo "This folder is not in your PATH yet. Add this line to ~/.bashrc or ~/.zshrc:"
		echo "  export PATH=\"$dir:\$PATH\"" ;;
	esac
}

fail() {
	echo "error: $1" >&2
	exit 1
}

main # at the end, so a download that stops halfway runs nothing

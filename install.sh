#!/bin/sh
# Installs the `jarvis` command on Linux and macOS.
#
# It downloads the latest release and checks it, or builds the source when there is no release and Go is
# installed. While the repository is private, it needs the GitHub CLI signed in (gh auth login).
#
#   JARVIS_VERSION      a release such as v1.2.0, or `source` to build; the latest release by default
#   JARVIS_INSTALL_DIR  where to put it; ~/.local/bin by default
set -eu

repo=gustavoz65/Jarvis-Agent
version=${JARVIS_VERSION:-latest}
dir=${JARVIS_INSTALL_DIR:-$HOME/.local/bin}

say() { printf '%s\n' "$*"; }
fail() { say "jarvis: $*" >&2; exit 1; }
has() { command -v "$1" >/dev/null 2>&1; }

case $(uname -s) in
Linux) os=linux ;;
Darwin) os=darwin ;;
*) fail "this script is for Linux and macOS; on Windows use install.ps1" ;;
esac
case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) arch=other ;; # only the source works there
esac

work=$(mktemp -d)
trap 'rm -rf "${work:?}"' EXIT
signed_in() { has gh && gh auth token >/dev/null 2>&1; }

# fetch NAME downloads a file of the release.
fetch() {
	set -- "$1" --repo "$repo" --pattern "$1" --dir "$work"
	if [ "$version" = latest ]; then
		url="https://github.com/$repo/releases/latest/download/$1"
	else
		url="https://github.com/$repo/releases/download/$version/$1"
		set -- "$@" "$version"
	fi
	name=$1
	shift
	if signed_in && gh release download "$@" 2>/dev/null; then
		return
	fi
	has curl && curl -fsSL --proto '=https' -o "$work/$name" "$url" 2>/dev/null
}

checked() {
	if has sha256sum; then
		(cd "$work" && grep " $1\$" checksums.txt | sha256sum -c - >/dev/null 2>&1)
	else
		(cd "$work" && grep " $1\$" checksums.txt | shasum -a 256 -c - >/dev/null 2>&1)
	fi
}

from_release() {
	file="jarvis_${os}_$arch.tar.gz"
	if [ "$arch" = other ] || [ "$version" = source ] || ! fetch "$file"; then
		return 1
	fi
	if ! fetch checksums.txt || ! checked "$file"; then
		fail "the download does not match its checksum; nothing was installed"
	fi
	mkdir "$work/bin"
	tar -C "$work/bin" -xzf "$work/$file"
}

from_source() {
	has go && has git || return 1
	say "Building from the source; the first time takes a few minutes…"
	set -- clone --quiet --depth 1 "https://github.com/$repo.git" "$work/src"
	if signed_in; then
		set -- -c credential.helper= -c credential.helper='!gh auth git-credential' "$@"
	fi
	GIT_TERMINAL_PROMPT=0 git "$@" || return 1
	commit=$(git -C "$work/src" rev-parse --short HEAD)
	mkdir "$work/bin"
	(cd "$work/src" && CGO_ENABLED=0 go build -trimpath -o "$work/bin/" \
		-ldflags "-s -w -X github.com/gustavoz65/jarvis-agent/internal/app.Version=$commit -X main.version=$commit" ./cmd/jarvis ./cmd/gateway)
}

if ! from_release; then
	case $version in latest | source) ;; *) fail "there is no release $version for $os/$arch, or it is not accessible" ;; esac
	from_source || fail "no release is accessible and the source could not be built.
  The repository may be private: sign in with 'gh auth login'. To build, install Go (go.dev/dl) and Git."
fi

mkdir -p "$dir"
# A new file and a rename: a running jarvis keeps the old one.
cp "$work/bin/jarvis" "$dir/.jarvis.new"
chmod 755 "$dir/.jarvis.new"
mv "$dir/.jarvis.new" "$dir/jarvis"
say "Installed $("$dir/jarvis" version) in $dir/jarvis"

case ":$PATH:" in
*":$dir:"*) say "Type: jarvis" ;;
*)
	case ${SHELL:-} in
	*/zsh) rc="$HOME/.zshrc" ;;
	*/bash) rc="$HOME/.bashrc" ;;
	*) rc="$HOME/.profile" ;;
	esac
	line="export PATH=\"$dir:\$PATH\""
	grep -qsF "$line" "$rc" || printf '\n# jarvis\n%s\n' "$line" >>"$rc"
	say "Added $dir to the PATH in $rc. Open a new terminal and type: jarvis"
	;;
esac

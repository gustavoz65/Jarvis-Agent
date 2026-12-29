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
case ${LC_ALL:-${LC_MESSAGES:-${LANG:-}}} in pt*) portuguese=1 ;; *) portuguese='' ;; esac
tr_() { if [ "$portuguese" ]; then printf '%s' "$2"; else printf '%s' "$1"; fi; }
live=''
moss='' plain=''
if [ -t 1 ]; then
	live=1
	[ "${NO_COLOR:-}" ] || moss=$(printf '\033[38;2;126;140;84m') plain=$(printf '\033[0m')
fi

# progress TEXT TOTAL draws a bar that grows with each line it reads, or counts them when TOTAL is 0.
progress() {
	started=$(date +%s) n=0
	[ ! "$live" ] || printf '\033[?25l' # the cursor would jump along the bar
	while read -r _; do
		n=$((n + 1))
		[ "$live" ] || continue
		spent=$(($(date +%s) - started))
		if [ "$2" -gt 0 ]; then
			part=$((n * 100 / $2))
			[ "$part" -le 100 ] || part=100
			bar=$(printf '%*s' $((part / 4)) '' | tr ' ' '#')
			printf '\r  %s  %s[%-25s] %3d%%  %ds%s ' "$1" "$moss" "$bar" "$part" "$spent" "$plain"
		else
			printf '\r  %s  %s%d  %ds%s ' "$1" "$moss" "$n" "$spent" "$plain"
		fi
	done
	[ ! "$live" ] || printf '\r\033[K\033[?25h'
}
finished() { say "  $1  ${moss}ok${plain}"; }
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
leave() { [ -z "$live" ] || printf '\033[?25h'; rm -rf "${work:?}"; }
trap leave EXIT # also gives the cursor back
trap 'exit 130' INT TERM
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
	finished "$(tr_ 'Downloading Jarvis' 'Baixando o Jarvis')"
}

from_source() {
	has go && has git || return 1
	say "  $(tr_ 'No release is available, so this machine will compile it. The first time takes some minutes.' 'Sem uma release pronta, esta máquina vai compilar. A primeira vez leva alguns minutos.')"
	set -- clone --quiet --depth 1 "https://github.com/$repo.git" "$work/src"
	if signed_in; then
		set -- -c credential.helper= -c credential.helper='!gh auth git-credential' "$@"
	fi
	GIT_TERMINAL_PROMPT=0 git "$@" || return 1
	finished "$(tr_ 'Downloading the project  ' 'Baixando o projeto     ')"
	mkdir "$work/bin"
	cd "$work/src"
	export CGO_ENABLED=0
	commit=$(git rev-parse --short HEAD)
	# Listing the packages downloads the libraries, and says how many there are to compile.
	text=$(tr_ 'Downloading the libraries' 'Baixando as bibliotecas')
	{ go list -deps ./cmd/jarvis ./cmd/gateway 2>&1 >"$work/packages" || touch "$work/failed"; } | tee "$work/log" | progress "$text" 0
	if [ ! -e "$work/failed" ]; then
		finished "$text"
		text=$(tr_ 'Compiling                ' 'Compilando             ')
		{ go build -v -trimpath -o "$work/bin/" -ldflags "-s -w -X github.com/gustavoz65/jarvis-agent/internal/app.Version=$commit -X main.version=$commit" \
			./cmd/jarvis ./cmd/gateway 2>&1 || touch "$work/failed"; } | tee "$work/log" | progress "$text" "$(wc -l <"$work/packages")"
	fi
	if [ -e "$work/failed" ]; then
		tail -n 15 "$work/log" >&2
		return 1
	fi
	finished "$text"
}

say
say "  ${moss}JARVIS${plain}  $(tr_ installing instalando)"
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
say "  $(tr_ Installed Instalado:) $("$dir/jarvis" version) $(tr_ in em) $dir/jarvis"
say

case ":$PATH:" in
*":$dir:"*) say "  $(tr_ 'Now type:' 'Agora digite:') ${moss}jarvis${plain}" ;;
*)
	case ${SHELL:-} in
	*/zsh) rc="$HOME/.zshrc" ;;
	*/bash) rc="$HOME/.bashrc" ;;
	*) rc="$HOME/.profile" ;;
	esac
	line="export PATH=\"$dir:\$PATH\""
	grep -qsF "$line" "$rc" || printf '\n# jarvis\n%s\n' "$line" >>"$rc"
	say "  $(tr_ "$dir is in the PATH of the next terminals. In this one, run:" "$dir está no PATH dos próximos terminais. Neste, rode:")"
	say "  ${moss}$line && jarvis${plain}"
	;;
esac

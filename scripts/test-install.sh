#!/usr/bin/env bash
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
home="$work/home"
failures=0

check() {
  local name=$1
  shift
  if "$@"; then
    echo "ok: $name"
  else
    echo "FAIL: $name"
    failures=$((failures + 1))
  fi
}

(cd "$repo" && scripts/build-release.sh v9.9.9-test "$work/release" >/dev/null)
(cd "$repo" && scripts/build-release.sh v9.9.10-test "$work/newer" >/dev/null)

mkdir -p "$work/fakes"
for tool in launchctl systemctl loginctl; do
  printf '#!/bin/sh\necho "%s $*" >> "%s/calls"\n' "$tool" "$work" >"$work/fakes/$tool"
  chmod +x "$work/fakes/$tool"
done

install() {
  env -i HOME="$home" PATH="$work/fakes:/usr/bin:/bin:/usr/sbin:/sbin" SHELL=/bin/zsh \
    HERDR_LINK_RELEASE_URL="file://$work/release" HERDR_LINK_SKIP_CORE=1 "$@" \
    sh "$work/release/install.sh" >"$work/out" 2>&1
}

installs_and_starts() {
  install HERDR_LINK_PORT=2300 && [ "$("$home/.local/bin/herdr-link" version)" = v9.9.9-test ]
}

launch_agent_is_right() {
  local plist="$home/Library/LaunchAgents/com.github.msharp9.herdr-link.plist"
  grep -q "<string>2300</string>" "$plist" && grep -q "Library/Logs/herdr-link.log" "$plist" &&
    plutil -lint "$plist" >/dev/null
}

launchd_loads_it() {
  grep -q "launchctl bootstrap gui/" "$work/calls" && grep -q "launchctl kickstart -k" "$work/calls"
}

systemd_unit_is_right() {
  grep -q -- "--port 2300 --log" "$home/.config/systemd/user/herdr-link.service"
}

systemd_starts_it() {
  grep -q "systemctl --user enable herdr-link.service" "$work/calls" &&
    grep -q "systemctl --user restart herdr-link.service" "$work/calls"
}

reinstall_replaces() {
  install HERDR_LINK_RELEASE_URL="file://$work/newer" HERDR_LINK_NO_SERVICE=1 &&
    [ "$("$home/.local/bin/herdr-link" version)" = v9.9.10-test ]
}

plist_escapes_paths() {
  local odd="$work/a&b <c>"
  install HERDR_LINK_BIN_DIR="$odd" && plutil -lint "$home/Library/LaunchAgents/com.github.msharp9.herdr-link.plist" >/dev/null &&
    grep -q 'a&amp;b &lt;c&gt;' "$home/Library/LaunchAgents/com.github.msharp9.herdr-link.plist"
}

unit_quotes_environment() {
  install HERDR_LINK_BIN_DIR="$work/with space" &&
    grep -q '^Environment="PATH=.*with space' "$home/.config/systemd/user/herdr-link.service"
}

refuses_port_22() {
  ! install HERDR_LINK_PORT=22 && grep -q "port 22" "$work/out"
}

accepts_binary_mode_checksums() {
  cp -R "$work/release" "$work/binary-mode"
  sed 's/  / */' "$work/release/checksums.txt" >"$work/binary-mode/checksums.txt"
  install HERDR_LINK_RELEASE_URL="file://$work/binary-mode" HERDR_LINK_NO_SERVICE=1
}

refuses_non_number() {
  ! install HERDR_LINK_PORT=ssh && grep -q "not a port number" "$work/out"
}

refuses_tampered_binary() {
  local asset
  asset="herdr-link-$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')"
  cp -R "$work/release" "$work/tampered"
  printf 'x' >>"$work/tampered/$asset"
  rm -rf "${home:?}"
  ! install HERDR_LINK_RELEASE_URL="file://$work/tampered" && grep -q "checksum" "$work/out" &&
    [ ! -e "$home/.local/bin/herdr-link" ]
}

check "installs the release's binary and starts the service" installs_and_starts
case $(uname -s) in
  Darwin)
    check "the LaunchAgent serves on the chosen port with a log" launch_agent_is_right
    check "launchd loads and restarts it" launchd_loads_it
    check "paths with XML characters are escaped in the LaunchAgent" plist_escapes_paths
    ;;
  Linux)
    check "the systemd unit serves on the chosen port with a log" systemd_unit_is_right
    check "systemd enables and restarts it" systemd_starts_it
    check "environment values with spaces are quoted in the unit" unit_quotes_environment
    ;;
esac
check "a reinstall replaces the binary with the newer release" reinstall_replaces
check "port 22 is refused" refuses_port_22
check "a port that isn't a number is refused" refuses_non_number
check "checksums written in binary mode (hash *name) are read" accepts_binary_mode_checksums
check "a binary that doesn't match its checksum is not installed" refuses_tampered_binary

if [ "$failures" -ne 0 ]; then
  echo "$failures failed"
  exit 1
fi

#!/bin/sh
# Install herdr-link on macOS or Linux and run it at login:
#   curl -fsSL https://github.com/msharp9/herdr-link/releases/latest/download/install.sh | sh
# Settings, from the environment:
#   HERDR_LINK_PORT          the link's port (default 2222; never 22)
#   HERDR_LINK_BIN_DIR       where herdr-link goes (default ~/.local/bin)
#   HERDR_LINK_NO_SERVICE=1  install only; don't run it at login
#   HERDR_LINK_SKIP_CORE=1   don't install herdr-core when it's missing
#   HERDR_LINK_RELEASE_URL   where to download from (default: this script's own release)
set -eu

fail() {
  echo "herdr-link install: $*" >&2
  exit 1
}

xml_escape() {
  printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g' -e 's/"/\&quot;/g'
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | cut -d' ' -f1
  else
    shasum -a 256 "$1" | cut -d' ' -f1
  fi
}

main() {
version="@VERSION@"
release_url=${HERDR_LINK_RELEASE_URL:-https://github.com/msharp9/herdr-link/releases/download/$version}
port=${HERDR_LINK_PORT:-2222}
bin_dir=${HERDR_LINK_BIN_DIR:-$HOME/.local/bin}
label=com.github.msharp9.herdr-link
core_installer=https://releases.herdr.dev/core/install.sh

case $port in
  '' | *[!0-9]*) fail "HERDR_LINK_PORT=$port is not a port number" ;;
esac
[ "$port" -ge 1 ] && [ "$port" -le 65535 ] || fail "HERDR_LINK_PORT=$port is not a TCP port"
[ "$port" -ne 22 ] || fail "port 22 belongs to this computer's own SSH server; choose another"

case $(uname -s) in
  Darwin) os=darwin os_name=macOS ;;
  Linux) os=linux os_name=Linux ;;
  *) fail "this installer is for macOS and Linux; on Windows use install.ps1" ;;
esac
case $(uname -m) in
  arm64 | aarch64) arch=arm64 ;;
  x86_64 | amd64) arch=amd64 ;;
  *) fail "no herdr-link build for $(uname -m)" ;;
esac
asset=herdr-link-$os-$arch

download=$(mktemp -d)
trap 'rm -rf "$download"' EXIT
echo "Installing herdr-link $version for $os_name ($arch)"
curl -fsSL "$release_url/checksums.txt" -o "$download/checksums.txt" || fail "couldn't download checksums.txt"
curl -fsSL "$release_url/$asset" -o "$download/$asset" || fail "couldn't download $asset"
expected=$(awk -v name="$asset" '{ sub(/^\*/, "", $2) } $2 == name { print $1 }' "$download/checksums.txt")
[ -n "$expected" ] || fail "checksums.txt has no entry for $asset"
[ "$(sha256 "$download/$asset")" = "$expected" ] || fail "$asset doesn't match its checksum; nothing was installed"

mkdir -p "$bin_dir"
chmod 755 "$download/$asset"
mv -f "$download/$asset" "$bin_dir/herdr-link.new"
mv -f "$bin_dir/herdr-link.new" "$bin_dir/herdr-link"
link="$bin_dir/herdr-link"
echo "  - Downloaded $asset and checked it against checksums.txt"
echo "  - Installed $("$link" version) at $link"

if command -v herdr-core >/dev/null 2>&1 || [ -x "$HOME/.local/bin/herdr-core" ]; then
  echo "  - herdr-core: already installed"
elif [ "${HERDR_LINK_SKIP_CORE:-}" = 1 ]; then
  echo "  - herdr-core: not installed (HERDR_LINK_SKIP_CORE=1)"
else
  core_log="$HOME/.local/state/herdr-link/herdr-core-install.log"
  mkdir -p "$(dirname "$core_log")"
  if curl -fsSL "$core_installer" -o "$download/herdr-core-install.sh" &&
    sh "$download/herdr-core-install.sh" >"$core_log" 2>&1; then
    echo "  - herdr-core: installed from herdr.dev (its output: $core_log)"
  else
    echo "  - herdr-core: DIDN'T INSTALL (see $core_log). Install it from https://herdr.dev/core/, then run this again" >&2
  fi
fi

if [ "${HERDR_LINK_NO_SERVICE:-}" = 1 ]; then
  echo "  - Not started at login (HERDR_LINK_NO_SERVICE=1). To run it: $link serve --port $port"
  exit 0
fi

login_shell=${SHELL:-/bin/sh}
service_path="$bin_dir:$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"

case $os in
  darwin)
    log="$HOME/Library/Logs/herdr-link.log"
    plist="$HOME/Library/LaunchAgents/$label.plist"
    mkdir -p "$(dirname "$plist")"
    cat >"$plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$label</string>
  <key>ProgramArguments</key>
  <array>
    <string>$(xml_escape "$link")</string>
    <string>serve</string>
    <string>--port</string>
    <string>$port</string>
    <string>--log</string>
    <string>$(xml_escape "$log")</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key><string>$(xml_escape "$service_path")</string>
    <key>SHELL</key><string>$(xml_escape "$login_shell")</string>
  </dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>30</integer>
</dict>
</plist>
EOF
    domain="gui/$(id -u)"
    launchctl bootout "$domain/$label" >/dev/null 2>&1 || true
    attempt=0
    until launchctl bootstrap "$domain" "$plist" 2>/dev/null; do
      attempt=$((attempt + 1))
      [ "$attempt" -lt 10 ] || fail "launchd didn't load $plist; try: launchctl bootstrap $domain $plist"
      sleep 1
    done
    launchctl kickstart -k "$domain/$label"
    echo "  - Runs at login (launchd $label), port $port"
    echo "  - Log: $log"
    first_step="If macOS asks whether herdr-link may accept incoming connections, click Allow."
    ;;
  linux)
    systemctl --user show-environment >/dev/null 2>&1 ||
      fail "no systemd user manager; start it yourself: $link serve --port $port"
    log="${XDG_STATE_HOME:-$HOME/.local/state}/herdr-link/herdr-link.log"
    unit_dir="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
    mkdir -p "$unit_dir"
    cat >"$unit_dir/herdr-link.service" <<EOF
[Unit]
Description=herdr-link: your other devices reach herdr here over Tailscale

[Service]
ExecStart="$link" serve --port $port --log "$log"
Environment="PATH=$service_path"
Environment="SHELL=$login_shell"
Restart=always
RestartSec=30

[Install]
WantedBy=default.target
EOF
    systemctl --user daemon-reload
    systemctl --user enable herdr-link.service >/dev/null
    systemctl --user restart herdr-link.service
    echo "  - Runs at login (systemd user unit herdr-link), port $port"
    echo "  - Log: $log"
    first_step="To keep it running after you log out: loginctl enable-linger"
    ;;
esac

echo
echo "Next:"
echo "  1. $first_step"
echo "  2. In the herdr phone app, add this computer with port $port."
echo "  3. The herdr desktop app, if you want it here: https://herdr.dev/download/"
echo
}

main "$@"

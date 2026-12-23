#!/bin/sh
set -e

REPO="pr1smx/luci-app-atv-mdns-relay"
BASE_URL="${BASE_URL:-https://github.com/${REPO}/releases/latest/download}"
TMPDIR="$(mktemp -d /tmp/atv-mdns-install.XXXXXX)"
trap 'rm -rf "$TMPDIR"' EXIT

download() {
	url="$1"
	out="$2"
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL "$url" -o "$out"
	elif command -v wget >/dev/null 2>&1; then
		wget -qO "$out" "$url"
	else
		echo "Error: curl or wget is required." >&2
		exit 1
	fi
}

detect_arch() {
	m="$(uname -m)"
	case "$m" in
		aarch64|arm64) echo "arm64" ;;
		x86_64|amd64) echo "amd64" ;;
		armv7*|armv6*) echo "armv7" ;;
		mips|mips64)
			# Detect ELF endianness from /bin/sh (byte 6: 01=little, 02=big)
			if command -v od >/dev/null 2>&1; then
				ei="$(od -An -t u1 -j 5 -N 1 /bin/sh 2>/dev/null | tr -d ' \n')"
				if [ "$ei" = "1" ]; then
					echo "mipsle"
				else
					echo "mips"
				fi
			else
				echo "mipsle"
			fi
			;;
		*)
			echo "Error: unsupported architecture '$m'." >&2
			exit 1
			;;
	esac
}

ARCH="$(detect_arch)"
BIN_NAME="atv-mdns-relay-linux-${ARCH}"
TAR_NAME="luci-app-atv-mdns-relay-files.tar.gz"

echo "Detected architecture: ${ARCH}"
echo "Downloading ${BIN_NAME}..."
download "${BASE_URL}/${BIN_NAME}" "${TMPDIR}/${BIN_NAME}"

echo "Downloading ${TAR_NAME}..."
download "${BASE_URL}/${TAR_NAME}" "${TMPDIR}/${TAR_NAME}"

tar -xzf "${TMPDIR}/${TAR_NAME}" -C "${TMPDIR}"

# Install binary
mv "${TMPDIR}/${BIN_NAME}" /usr/bin/atv-mdns-relay
chmod 755 /usr/bin/atv-mdns-relay

# Preserve existing UCI config if already present
if [ -f /etc/config/atv-mdns-relay ]; then
	echo "Keeping existing /etc/config/atv-mdns-relay"
else
	cp "${TMPDIR}/root/etc/config/atv-mdns-relay" /etc/config/atv-mdns-relay
	chmod 644 /etc/config/atv-mdns-relay
fi

# Install init script, menu, ACL, and LuCI JS view
mkdir -p /etc/init.d /usr/share/luci/menu.d /usr/share/rpcd/acl.d /www/luci-static/resources/view
cp "${TMPDIR}/root/etc/init.d/atv-mdns-relay" /etc/init.d/atv-mdns-relay
chmod 755 /etc/init.d/atv-mdns-relay

cp "${TMPDIR}/root/usr/share/luci/menu.d/luci-app-atv-mdns-relay.json" /usr/share/luci/menu.d/luci-app-atv-mdns-relay.json
chmod 644 /usr/share/luci/menu.d/luci-app-atv-mdns-relay.json

cp "${TMPDIR}/root/usr/share/rpcd/acl.d/luci-app-atv-mdns-relay.json" /usr/share/rpcd/acl.d/luci-app-atv-mdns-relay.json
chmod 644 /usr/share/rpcd/acl.d/luci-app-atv-mdns-relay.json

cp "${TMPDIR}/htdocs/luci-static/resources/view/atv-mdns-relay.js" /www/luci-static/resources/view/atv-mdns-relay.js
chmod 644 /www/luci-static/resources/view/atv-mdns-relay.js

# Clear LuCI caches and reload rpcd / service
rm -rf /tmp/luci-indexcache* /tmp/luci-modulecache/
/etc/init.d/rpcd restart >/dev/null 2>&1 || true
/etc/init.d/atv-mdns-relay enable >/dev/null 2>&1 || true
/etc/init.d/atv-mdns-relay restart >/dev/null 2>&1 || true

echo ""
echo "Installation complete!"
echo "Open LuCI -> 服务 -> Apple TV 跨网发现 (/cgi-bin/luci/admin/services/atv-mdns-relay)"
echo "Note: the service is disabled by default until you configure and enable it in LuCI."

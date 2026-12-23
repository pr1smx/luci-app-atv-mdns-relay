#!/bin/sh
set -e

PURGE=0
if [ "${1:-}" = "--purge" ]; then
	PURGE=1
fi

if [ -x /etc/init.d/atv-mdns-relay ]; then
	/etc/init.d/atv-mdns-relay stop >/dev/null 2>&1 || true
	/etc/init.d/atv-mdns-relay disable >/dev/null 2>&1 || true
fi

rm -f /usr/bin/atv-mdns-relay
rm -f /etc/init.d/atv-mdns-relay
rm -f /usr/share/luci/menu.d/luci-app-atv-mdns-relay.json
rm -f /usr/share/rpcd/acl.d/luci-app-atv-mdns-relay.json
rm -f /www/luci-static/resources/view/atv-mdns-relay.js

if [ "$PURGE" -eq 1 ]; then
	rm -f /etc/config/atv-mdns-relay
	echo "Removed config /etc/config/atv-mdns-relay"
else
	echo "Kept config /etc/config/atv-mdns-relay (pass --purge to remove)"
fi

rm -rf /tmp/luci-indexcache* /tmp/luci-modulecache/
/etc/init.d/rpcd restart >/dev/null 2>&1 || true

echo "Uninstall complete."

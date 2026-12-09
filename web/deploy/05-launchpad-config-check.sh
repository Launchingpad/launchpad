#!/bin/sh
# Runs before the image renders its templates (the official nginx entrypoint
# runs /docker-entrypoint.d/*.sh in name order). It only prints notices.
# It never stops the start. It prints no value of a variable except the fixed
# image default below.
set -eu

default_upstream='http://srv-captain--launchpad-api:8080'

# The old CapRover way: a Dockerfile CMD wrote the variable
# LAUNCHPAD_NGINX_CONF over the image's template. A mount of an older template
# does the same. If the template on disk is not this image's own, it does not
# read LAUNCHPAD_API_UPSTREAM.
t=/etc/nginx/templates/default.conf.template
if ! grep -q 'LAUNCHPAD_API_UPSTREAM' "$t" 2>/dev/null; then
	echo "launchpad: NOTICE: $t is not this image's own config: an old command or an older mounted file replaced it, and it does not read LAUNCHPAD_API_UPSTREAM." >&2
	echo "launchpad: NOTICE: On CapRover deploy this image by image name, with no custom command (docs/caprover.md). With compose, use the template of the same release." >&2
fi
if [ -n "${LAUNCHPAD_NGINX_CONF:-}" ]; then
	echo "launchpad: NOTICE: LAUNCHPAD_NGINX_CONF is set. This image does not read it. After the switch to image-name deploy, remove it (docs/caprover.md)." >&2
fi
if [ "${LAUNCHPAD_API_UPSTREAM:-}" = "$default_upstream" ]; then
	echo "launchpad: info: /api goes to $default_upstream (the default). It answers 502 if your API app has another name: set LAUNCHPAD_API_UPSTREAM." >&2
fi
if [ -z "${WEB_HOST:-}" ]; then
	echo "launchpad: WARNING: WEB_HOST is empty. Every request will get 421. Set it to the public host name." >&2
fi
exit 0

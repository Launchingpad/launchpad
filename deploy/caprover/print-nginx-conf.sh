#!/bin/sh
# Print the value of the web app variable LAUNCHPAD_NGINX_CONF, ready to
# paste into CapRover (App Configs, Environmental Variables).
#   deploy/caprover/print-nginx-conf.sh APP_NAME
# APP_NAME is the app name you gave the template (default `launchpad`). The
# output is the production nginx config with the API upstream set to
# http://srv-captain--APP_NAME-api:8080 and no YAML indent. It holds no
# secret. POSIX sh and sed only.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
src="$here/../nginx/default.conf.template"
app=${1:-launchpad}
case "$app" in
'' | *[!a-z0-9-]*) echo "print-nginx-conf: APP_NAME must be lower-case letters, digits and -" >&2; exit 1 ;;
esac
[ -f "$src" ] || { echo "print-nginx-conf: missing $src" >&2; exit 1; }
sed "s#http://app:8080#http://srv-captain--${app}-api:8080#g" "$src"

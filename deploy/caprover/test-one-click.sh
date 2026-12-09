#!/usr/bin/env bash
# Checks the CapRover one-click template and the web image's own config.
#   deploy/caprover/test-one-click.sh
# 1. The YAML parses (needs ruby; skipped with a message when it is missing).
# 2. A $$ is always the start of a CapRover variable ($$cap_...).
# 3. The web app is made from the image name plus environment variables: no
#    dockerfileLines, no CMD and no LAUNCHPAD_NGINX_CONF in the web app. Only
#    the silo app keeps dockerfileLines.
# 4. The web app has containerHttpPort '8080' and sets LAUNCHPAD_API_UPSTREAM to the API app's CapRover name.
# 5. The web image's template (web/deploy/default.conf.template) is the SAME
#    file as the one the stacks mount (deploy/nginx/default.conf.template),
#    and the Dockerfile ships it, sets the envsubst filter and the default
#    upstream, and exposes 8080.
# 6. The template reads its upstream from LAUNCHPAD_API_UPSTREAM only, and
#    both compose files set it to the compose service.
# 7. docs/caprover.md has no Dockerfile or CMD line for the web app and no
#    "Method <n>" text.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
yml="$here/one-click-app.yml"
guide="$repo/docs/caprover.md"
fail() { echo "test-one-click: FAIL: $*" >&2; exit 1; }

if command -v ruby >/dev/null 2>&1; then
	ruby -ryaml -e 'YAML.load_file(ARGV[0])' "$yml" || fail "the YAML does not parse"
	echo "ok: the YAML parses"
else
	echo "skip: ruby is not installed, the YAML parse check did not run"
fi

# shellcheck disable=SC2016  # $$cap_ is literal text, not a variable
if sed 's/\$\$cap_//g' "$yml" | grep -n '\$\$' >&2; then
	fail "a \$\$ that is not \$\$cap_"
fi
echo "ok: every \$\$ is a CapRover variable"

# The web app block: from its service line to the next top-level key.
web=$(awk '/^  \$\$cap_appname:$/ { on = 1; print; next } on && /^[^ ]|^  [^ ]/ { exit } on { print }' "$yml")
[ -n "$web" ] || fail "no web app block in $yml"
# shellcheck disable=SC2016  # $$cap_ is literal text, not a variable
printf '%s\n' "$web" | grep -qF 'image: ghcr.io/launchingpad/launchpad-web:$$cap_launchpad_version' ||
	fail "the web app is not made from the launchpad-web image name"
if printf '%s\n' "$web" | grep -nE 'dockerfileLines|CMD|FROM|LAUNCHPAD_NGINX_CONF' >&2; then
	fail "the web app has Dockerfile lines, a command or LAUNCHPAD_NGINX_CONF"
fi
echo "ok: the web app is made from the image name, with no Dockerfile lines"
printf '%s\n' "$web" | grep -qxF "      containerHttpPort: '8080'" ||
	fail "the web app's containerHttpPort is not '8080' (the image listens on 8080)"
echo "ok: the web app's container port is 8080"
# shellcheck disable=SC2016  # $$cap_ is literal text, not a variable
printf '%s\n' "$web" | grep -qxF '      LAUNCHPAD_API_UPSTREAM: http://srv-captain--$$cap_appname-api:8080' ||
	fail "the web app does not point LAUNCHPAD_API_UPSTREAM at the API app"
echo "ok: the web app points at the API app"
if grep -n 'http://app:' "$yml" >&2; then fail "the template still has http://app:"; fi

# The silo app keeps its CMD; $$ in a shell is the process id.
if grep -n '^ *- CMD ' "$yml" | grep '\$\$' >&2; then
	fail "a CMD line holds \$\$"
fi
echo "ok: no \$\$ in a CMD line"

# The web image's template is the stacks' template.
cmp -s "$repo/web/deploy/default.conf.template" "$repo/deploy/nginx/default.conf.template" ||
	fail "web/deploy/default.conf.template differs from deploy/nginx/default.conf.template; copy the second over the first"
echo "ok: the web image ships the same nginx template as the stacks"
docker="$repo/web/Dockerfile"
grep -qxF 'COPY deploy/default.conf.template /etc/nginx/templates/default.conf.template' "$docker" ||
	fail "web/Dockerfile does not copy deploy/default.conf.template"
grep -qE '^ENV NGINX_ENVSUBST_FILTER="\^\(WEB_HOST\|API_ORIGIN\|FILES_ORIGIN\|LAUNCHPAD_API_UPSTREAM\)\$"$' "$docker" ||
	fail "web/Dockerfile does not set NGINX_ENVSUBST_FILTER to the four variables"
grep -qxF 'ENV LAUNCHPAD_API_UPSTREAM="http://srv-captain--launchpad-api:8080"' "$docker" ||
	fail "web/Dockerfile does not default LAUNCHPAD_API_UPSTREAM to the CapRover name"
grep -qxF 'EXPOSE 8080' "$docker" || fail "web/Dockerfile does not expose 8080"
echo "ok: web/Dockerfile ships the template with the filter and the default upstream"

tpl="$repo/deploy/nginx/default.conf.template"
if grep -nE '^[^#]*http://app' "$tpl" >&2; then fail "the nginx template has a fixed upstream"; fi
# shellcheck disable=SC2016  # $devops_api is nginx text, not a shell variable
n_set=$(grep -c 'set \$devops_api \${LAUNCHPAD_API_UPSTREAM};' "$tpl")
# shellcheck disable=SC2016
n_all=$(grep -c 'set \$devops_api ' "$tpl")
if [ "$n_set" -lt 1 ] || [ "$n_set" != "$n_all" ]; then fail "a proxy location does not take its upstream from LAUNCHPAD_API_UPSTREAM"; fi
for f in "$repo/docker-compose.yml" "$repo/deploy/docker-compose.yml"; do
	grep -qxF '      LAUNCHPAD_API_UPSTREAM: http://app:8080' "$f" || fail "$f does not set LAUNCHPAD_API_UPSTREAM"
done
echo "ok: the template reads LAUNCHPAD_API_UPSTREAM; the compose files set it"

if grep -nE '^(FROM|CMD) |dockerfileLines.*web' "$guide" | grep -v 'FROM nginx' >&2; then
	fail "docs/caprover.md has a Dockerfile or CMD line"
fi
if grep -nE 'Method [0-9]' "$guide" >&2; then
	fail "docs/caprover.md numbers a deploy method; name the box only"
fi
echo "ok: the guide has no Dockerfile or CMD line for the web app"

echo "test-one-click: PASS"

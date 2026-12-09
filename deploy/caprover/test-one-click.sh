#!/usr/bin/env bash
# Checks the CapRover one-click template.
#   deploy/caprover/test-one-click.sh
# 1. one-click-app.yml equals what gen-one-click.sh makes now (no drift from
#    the .in file or from deploy/nginx/default.conf.template).
# 2. The YAML parses (needs ruby; skipped with a message when it is missing).
# 3. A $$ is always the start of a CapRover variable ($$cap_...).
# 4. The web and silo CMD lines hold no $$ (in a shell, $$ is the process id).
# 5. The web nginx config has no leftover http://app: upstream.
# 6. print-nginx-conf.sh prints the same config as the template holds, with
#    the app name filled in and no indent.
# 7. The web CMD and FROM lines in docs/caprover.md equal the template's, and
#    the guide has no "Method <n>" text.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
yml="$here/one-click-app.yml"
fail() { echo "test-one-click: FAIL: $*" >&2; exit 1; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

"$here/gen-one-click.sh" "$work/generated.yml"
if ! diff -u "$yml" "$work/generated.yml" >"$work/diff"; then
	cat "$work/diff" >&2
	fail "one-click-app.yml is out of date; run deploy/caprover/gen-one-click.sh"
fi
echo "ok: one-click-app.yml is current"

if command -v ruby >/dev/null 2>&1; then
	ruby -ryaml -e 'YAML.load_file(ARGV[0])' "$yml" || fail "the YAML does not parse"
	echo "ok: the YAML parses"
else
	echo "skip: ruby is not installed, the YAML parse check did not run"
fi

# Every $$ must be followed by cap_.
# shellcheck disable=SC2016  # $$cap_ is literal text, not a variable
if sed 's/\$\$cap_//g' "$yml" | grep -n '\$\$' >&2; then
	fail "a \$\$ that is not \$\$cap_"
fi
echo "ok: every \$\$ is a CapRover variable"

if grep -n '^ *- CMD ' "$yml" | grep '\$\$' >&2; then
	fail "a CMD line holds \$\$"
fi
echo "ok: no \$\$ in a CMD line"

if grep -n 'http://app:' "$yml" >&2; then
	fail "the nginx config in the template still points at http://app:"
fi
# shellcheck disable=SC2016  # $$cap_ is literal text, not a variable
grep -q 'http://srv-captain--\$\$cap_appname-api:8080' "$yml" ||
	fail "the nginx config does not point at the API app"
echo "ok: the nginx config points at the API app"

# print-nginx-conf.sh output equals the block in the generated file with the
# 8 space indent removed and $$cap_appname set to a test name.
"$here/print-nginx-conf.sh" demo >"$work/printed.conf"
# shellcheck disable=SC2016 # $$cap_appname is a literal CapRover placeholder
awk '
/^      LAUNCHPAD_NGINX_CONF: \|$/ { on = 1; next }
on && /^        / { print substr($0, 9); next }
on && /^$/ { print ""; next }
on { exit }
' "$yml" | sed 's/\$\$cap_appname/demo/g' >"$work/block.conf"
cmp -s "$work/printed.conf" "$work/block.conf" ||
	fail "print-nginx-conf.sh differs from the nginx block in one-click-app.yml"
grep -q 'http://srv-captain--demo-api:8080' "$work/printed.conf" ||
	fail "print-nginx-conf.sh did not set the API upstream"
if grep -q '\$\$' "$work/printed.conf"; then
	fail "print-nginx-conf.sh output holds a \$\$"
fi
echo "ok: print-nginx-conf.sh matches the template"
# The guide tells the operator to paste two lines for the web app. They must
# match the template (.in file), or an update breaks the web app.
guide="$here/../../docs/caprover.md"
tpl_cmd=$(grep -F -- '- CMD ["/bin/sh", "-c", "printf' "$here/one-click-app.yml.in" | sed 's/^ *- //')
[ -n "$tpl_cmd" ] || fail "no web CMD line in one-click-app.yml.in"
guide_cmds=$(grep -F -- 'CMD ["/bin/sh", "-c", "printf' "$guide" || true)
[ -n "$guide_cmds" ] || fail "docs/caprover.md has no web CMD line"
while IFS= read -r line; do
	line=${line#"${line%%[![:space:]]*}"}
	[ "$line" = "$tpl_cmd" ] || fail "a CMD line in docs/caprover.md differs from the template's: $line"
done <<<"$guide_cmds"
echo "ok: the guide's web CMD lines equal the template's"
# shellcheck disable=SC2016  # $$cap_ is literal text, not a variable
tpl_from=$(grep -F -- '- FROM ghcr.io/launchingpad/launchpad-web:' "$here/one-click-app.yml.in" | sed 's/^ *- //; s/\$\$cap_launchpad_version/<version>/')
[ -n "$tpl_from" ] || fail "no web FROM line in one-click-app.yml.in"
grep -qxF -- "$tpl_from" "$guide" || fail "docs/caprover.md has no line equal to the template's web FROM line ($tpl_from)"
echo "ok: the guide's web FROM line equals the template's"
# The CapRover box numbers differ between versions. The guide names the
# boxes only.
if grep -nE 'Method [0-9]' "$guide" >&2; then
	fail "docs/caprover.md numbers a deploy method; name the box only"
fi
echo "ok: the guide names the deploy boxes without numbers"

echo "test-one-click: PASS"

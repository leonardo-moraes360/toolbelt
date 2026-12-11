#!/bin/sh
# Blue node step for sqli-podman: inspects the target construct on the internal
# network and reports detection for the paired blue-sqli playbook.
set -eu

if grep -q 'db.query("SELECT \* FROM users WHERE user=' /usr/local/bin/target.sh; then
    printf 'defense=detected check=blue-sqli-concat\n'
    exit 0
fi
printf 'defense=missed\n'
exit 1

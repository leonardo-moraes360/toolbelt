#!/bin/sh
# Minimal deliberately vulnerable SQLi demonstration target (lab-local only).
# Listens on 0.0.0.0:8080 inside the lab's internal, egress-denied network and
# emits the string-concatenated query construct inspected by blue-sqli checks.
set -eu

printf '%s\n' 'target: listening on :8080 (lab-local internal network only)'
printf '%s\n' 'row := db.query("SELECT * FROM users WHERE user='\''" + user + "'\'' AND pass='\''" + pass + "'\''")'

while true; do
    printf 'HTTP/1.1 200 OK\r\nContent-Type: text/plain\r\nConnection: close\r\n\r\nauth=bypassed rows=2 query=SELECT * FROM users WHERE user='\''admin'\'' OR '\''1'\''='\''1'\''\n' \
        | nc -l -p 8080 -w 2 >/dev/null 2>&1 || true
done

#!/bin/bash
# SPDX-License-Identifier: MIT
# The run behind results/others.log, as user stefan in ~/bench on the test server.
export XDG_RUNTIME_DIR=/run/user/1001
cd ~/bench
mem() { podman stats --no-stream --format '{{.MemUsage}}' "$1" | cut -d/ -f1; }
peak() { podman exec "$1" cat /sys/fs/cgroup/memory.peak 2>/dev/null || echo n/a; }
R=(-url http://127.0.0.1:18102/v0/check_email -H 'Content-Type: application/json' -body '{"to_email":"{email}"}' -timeout 60s)
T=(-url 'http://127.0.0.1:18103/?email={email}' -method GET -H 'Authorization: benchtoken' -timeout 60s)
A=(-url 'http://127.0.0.1:18104/v1/{email}/verification' -method GET -timeout 60s)
{
for n in reacher truemail aftership; do echo "${n}_idle_mem $(mem bench-$n)"; done
echo "== reacher accuracy"; ./load "${R[@]}" -emails addresses.txt -c 1 -record acc-reacher.jsonl
echo "== truemail accuracy"; ./load "${T[@]}" -emails addresses.txt -c 1 -record acc-truemail.jsonl
echo "== aftership accuracy"; ./load "${A[@]}" -emails addresses.txt -c 1 -record acc-aftership.jsonl
echo "== reacher load"; ./load "${R[@]}" -emails load-real.txt -n 100 -c 10
echo "reacher_after_load_mem $(mem bench-reacher) peak $(peak bench-reacher)"
echo "== truemail load"; ./load "${T[@]}" -emails load-real.txt -n 100 -c 10
echo "truemail_after_load_mem $(mem bench-truemail) peak $(peak bench-truemail)"
echo "== aftership load"; ./load "${A[@]}" -emails load-real.txt -n 5000 -c 10
echo "aftership_after_load_mem $(mem bench-aftership) peak $(peak bench-aftership)"
echo DONE
} > others.log 2>&1

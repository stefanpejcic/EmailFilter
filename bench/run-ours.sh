#!/bin/bash
# SPDX-License-Identifier: MIT
# The run behind results/ours.log, as user stefan in ~/bench on the test server.
# runs as stefan in ~/bench
export XDG_RUNTIME_DIR=/run/user/1001
cd ~/bench
B='{"email":"{email}"}'
H='Content-Type: application/json'
mem() { podman stats --no-stream --format '{{.MemUsage}}' "$1" | cut -d/ -f1; }
peak() { podman exec "$1" cat /sys/fs/cgroup/memory.peak 2>/dev/null || echo n/a; }
{
echo "ef2_idle_mem $(mem bench-ef2)"
echo "ef1_idle_mem $(mem bench-ef1)"
echo "== ef2 cold"; ./load -url http://127.0.0.1:18100/filter-email -H "$H" -body "$B" -emails addresses.txt -c 1 -record acc-ef2-cold.jsonl
echo "== ef2 warm"; ./load -url http://127.0.0.1:18100/filter-email -H "$H" -body "$B" -emails load-real.txt -n 5000 -c 10
echo "ef2_after_load_mem $(mem bench-ef2) peak $(peak bench-ef2)"
echo "== ef1 load"; ./load -url http://127.0.0.1:18101/filter-email -H "$H" -body "$B" -emails load-real.txt -n 100 -c 10 -timeout 30s
echo "ef1_after_load_mem $(mem bench-ef1) peak $(peak bench-ef1)"
echo DONE
} > ours.log 2>&1

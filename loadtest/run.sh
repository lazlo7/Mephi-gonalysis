#!/usr/bin/env bash
set -euo pipefail

host="http://$(minikube -p gonalysis ip)"
cluster=(kubectl --context gonalysis -n gonalysis)
"${cluster[@]}" rollout status deployment/gonalysis --timeout=150s
"${cluster[@]}" wait --for=condition=ScalingActive hpa/gonalysis --timeout=180s
curl -fsS --max-time 5 "$host/analyze" -o /dev/null

out="loadtest/results/$(date +%Y%m%d-%H%M%S)"
mkdir -p "$out"
echo "Recording $host in $out"
failed=0

run_ingestion() {
    local users=$1 duration=$2 prefix="$out/$3"
    date -Is > "$prefix-start.txt"
    .venv/bin/locust -f loadtest/locustfile.py -H "$host" --headless --only-summary \
        --reset-stats -u "$users" -r 25 -t "$duration" --csv "$prefix" --tags ingest \
        > "$prefix.log" 2>&1 &
    local traffic=$!
    trap "kill $traffic 2>/dev/null || true" EXIT
    local n=0
    while kill -0 "$traffic" 2>/dev/null; do
        # Probe the read path separately from Locust's ingestion statistics.
        local code
        code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 2 "$host/analyze") || code=000
        echo "$(date -Is) $code" >> "$prefix-availability.log"
        if (( n % 10 == 0 )); then
            {
                date -Is
                "${cluster[@]}" get hpa gonalysis
                "${cluster[@]}" get deployment gonalysis
                "${cluster[@]}" top pods
            } | tee -a "$prefix-scaling.log"
        fi
        n=$((n+1))
        sleep 1
    done
    # Locust exits nonzero for failed requests. Keep both stages and report it at the end.
    if ! wait "$traffic"; then
        failed=1
    fi
    trap - EXIT
    date -Is > "$prefix-end.txt"
    cat "$prefix"_stats.csv
}

# Include time for the ramp-up before the measurement interval.
run_ingestion 50 303s sustained
# Allow 5% headroom above the 1000 RPS requirement.
run_ingestion 105 66s peak
"${cluster[@]}" describe hpa gonalysis > "$out/hpa.txt"
exit "$failed"

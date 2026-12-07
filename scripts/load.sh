#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
rate=${1:-500}
duration=${2:-5m}
base=${BASE:-http://telemetry.test}
dir="results/$(date -u +%Y%m%dT%H%M%SZ)-$rate"
mkdir -p "$dir"
# Repeat a deterministic cycle with one spike every 25 observations.
for ((i=0;i<100;i++)); do
  value=$((98+i%5))
  if ((i%25==0)); then value=240; fi
  body=$(printf '{"timestamp":"%s","cpu":45,"rps":%d}' "$(date -u +%FT%TZ)" "$value" | base64 -w0)
  printf '{"method":"POST","url":"%s/ingest","header":{"Content-Type":["application/json"]},"body":"%s"}\n' "$base" "$body"
done > "$dir/targets.jsonl"
kubectl --context telemetry-lab -n telemetry get hpa -w > "$dir/hpa.log" &
watcher=$!
trap 'kill "$watcher" 2>/dev/null || true' EXIT
(
  while true; do
    printf '%s ' "$(date -u +%FT%TZ)"
    curl --max-time 2 -s -o /dev/null -w '%{http_code}' "$base/readyz" || true
    echo
    sleep 1
  done
) > "$dir/availability.log" &
prober=$!
trap 'kill "$watcher" "$prober" 2>/dev/null || true' EXIT
start=$(date +%s)
vegeta attack -format=json -targets="$dir/targets.jsonl" -rate="$rate/s" -duration="$duration" -timeout=3s > "$dir/requests.bin"
end=$(date +%s)
vegeta report "$dir/requests.bin" | tee "$dir/report.txt"
vegeta report -type=json "$dir/requests.bin" > "$dir/report.json"
awk '{n++; ok+=($2=="200")} END{if(n)printf "Readiness %.2f%% (%d/%d)\n",100*ok/n,ok,n}' "$dir/availability.log"
echo "$dir"
for metric in anomalies replicas; do
  query='sum(increase(telemetry_anomalies_total[1m]))'
  if [[ $metric == replicas ]]; then
    query='kube_deployment_status_replicas_available{namespace="telemetry",deployment="telemetry"}'
  fi
  encoded=$(python3 -c 'import sys, urllib.parse; print(urllib.parse.quote(sys.argv[1], safe=""))' "$query")
  api="/api/v1/namespaces/monitoring/services/http:monitor-kube-prometheus-st-prometheus:http-web/proxy"
  kubectl --context telemetry-lab get --raw "$api/api/v1/query_range?query=$encoded&start=$start&end=$end&step=5" > "$dir/$metric.json"
  python3 -c 'import json,sys; r=json.load(open(sys.argv[1])); sys.exit(0 if r.get("status")=="success" and r["data"]["result"] else "Prometheus: нет данных в "+sys.argv[1])' "$dir/$metric.json"
done

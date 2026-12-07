#!/usr/bin/env bash
set -euo pipefail
base=${BASE:-http://telemetry.test}
dir="results/cache-$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p "$dir"
# Fill the window, then keep the underlying data fixed during both read tests.
for ((i=0;i<51;i++)); do
  curl -fsS -o /dev/null -H 'Content-Type: application/json' -d "{\"timestamp\":\"$(date -u +%FT%TZ)\",\"cpu\":45,\"rps\":100}" "$base/ingest"
done
for mode in off on on off; do
  run=$(date +%s%N)
  printf 'GET %s/analyze?cache=%s\n' "$base" "$mode" | vegeta attack -rate=500/s -duration=20s > "$dir/$mode-$run.bin"
  vegeta report -type=json "$dir/$mode-$run.bin" > "$dir/$mode-$run.json"
done
python3 - "$dir" <<'PY'
import json, pathlib, statistics, sys
p = pathlib.Path(sys.argv[1])
means = {}
for mode in ("off", "on"):
    reports = [json.loads(f.read_text()) for f in p.glob(mode+"-*.json")]
    if any(r["success"] != 1 for r in reports):
        sys.exit("Ошибки HTTP: сравнение некорректно")
    means[mode] = statistics.mean(r["latencies"]["mean"] for r in reports)
    print(mode, round(means[mode]/1e6, 3), "ms")
print(f"Снижение средней задержки: {100*(1-means['on']/means['off']):.1f}%")
PY

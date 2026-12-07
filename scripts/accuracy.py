"""Check one-step forecasts and labeled RPS anomalies through the actual API."""
import datetime
import json
import os
import random
import urllib.request

base = os.environ.get("BASE", "http://telemetry.test")
rng = random.Random(42)
samples = 500
tp = fp = tn = fn = accurate = 0
forecast = None
for i in range(50 + samples):
    spike = i >= 50 and (i - 50) % 25 == 0
    observed = (240 if spike else 100) + rng.uniform(-5, 5)
    body = json.dumps({
        "timestamp": datetime.datetime.now(datetime.timezone.utc).isoformat(),
        "cpu": 45, "rps": observed,
    }).encode()
    req = urllib.request.Request(base + "/ingest", body, {"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=5) as response:
        result = json.load(response)
    if i >= 50:
        assert result["baseline_ready"]
        accurate += abs(forecast - observed) / observed <= 0.10
        alarm = result["rps_anomaly"]
        tp += spike and alarm
        fp += not spike and alarm
        tn += not spike and not alarm
        fn += spike and not alarm
    forecast = result["forecast_next_rps"]

fpr = fp / (fp + tn)
print(f"n={samples} TP={tp} FP={fp} TN={tn} FN={fn}")
print(f"forecast_within_10pct={accurate/samples:.2%} FPR={fpr:.2%}")
if accurate / samples <= .70 or fpr >= .10 or tp == 0:
    raise SystemExit(1)

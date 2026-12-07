#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
profile=telemetry-lab
minikube start -p "$profile" --driver=docker --cpus="${MINIKUBE_CPUS:-2}" --memory=6144
minikube -p "$profile" addons enable ingress
minikube -p "$profile" addons enable metrics-server
k=(kubectl --context "$profile")
h=(helm --kube-context "$profile")
docker build -f Dockerfile -t telemetry:vm .
minikube -p "$profile" image load telemetry:vm
"${k[@]}" create namespace telemetry --dry-run=client -o yaml | "${k[@]}" apply -f -
"${h[@]}" upgrade --install cache oci://registry-1.docker.io/bitnamicharts/redis --version 23.1.3 -n telemetry -f deploy/redis-values.yaml --wait --timeout 10m
"${k[@]}" -n telemetry apply -f deploy/api.yaml
"${k[@]}" -n telemetry rollout restart deploy/telemetry
"${k[@]}" -n telemetry rollout status deploy/telemetry --timeout=3m
helm repo add prometheus-community https://prometheus-community.github.io/helm-charts --force-update
helm repo update prometheus-community
"${h[@]}" upgrade --install monitor prometheus-community/kube-prometheus-stack --version 69.8.2 -n monitoring --create-namespace -f deploy/monitor-values.yaml --wait --timeout 15m
"${k[@]}" -n telemetry apply -f deploy/monitor.yaml
"${k[@]}" -n telemetry create configmap telemetry-dashboards --from-file=monitoring/ --dry-run=client -o yaml | "${k[@]}" apply -f -
"${k[@]}" -n telemetry label configmap telemetry-dashboards grafana_dashboard=1 --overwrite
"${k[@]}" -n ingress-nginx rollout status deployment/ingress-nginx-controller --timeout=3m
"${k[@]}" -n telemetry get pod,svc,ingress,hpa

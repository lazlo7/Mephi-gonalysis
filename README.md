# Gonalysis

A Go HTTP service that forecasts CPU usage and request rate using a 50-sample
rolling mean. Starting with sample 51, it flags values more than two standard
deviations from the previous 50. Replicas share one stream and a 60-second
analysis cache in Redis. New writes invalidate the cache.

## Quick start

Run from the repository root with Docker Compose and port 8080 free.

```sh
docker compose up --build -d --wait
curl -i http://localhost:8080/ready
curl -i http://localhost:8080/metrics \
  -H 'Content-Type: application/json' \
  -d '{"timestamp":1735689600,"cpu":45.7,"rps":850}'
curl -i http://localhost:8080/analyze
```

| Endpoint        | Purpose                                                      |
|-----------------|--------------------------------------------------------------|
| `POST /metrics` | Submit Unix time in seconds, CPU (0-100%) and RPS (>= 0).    |
| `GET /analyze`  | Get forecasts and anomaly flags. Returns 204 before a write. |
| `GET /metrics`  | Scrape Prometheus metrics for one replica.                   |
| `GET /health`   | Check the Go process.                                        |
| `GET /ready`    | Check Redis connectivity.                                    |

Stop with `docker compose down --volumes`. Restarting Redis clears the history.

## Minikube

Use Docker on Linux, Minikube, kubectl and Helm. The cluster needs 4 CPUs
and 6144 MB of memory. NGINX exposes `/metrics` and `/analyze`. The HPA
scales from 2 to 5 replicas at a target of 70% CPU utilization.

```sh
minikube start -p gonalysis --driver=docker --cpus=4 --memory=6144 \
  --kubernetes-version=v1.37.0 --addons=metrics-server,ingress
kubectl --context gonalysis -n ingress-nginx rollout status deployment/ingress-nginx-controller
docker build -t gonalysis:local .
minikube -p gonalysis image load gonalysis:local
helm upgrade --install redis oci://registry-1.docker.io/bitnamicharts/redis \
  --version 28.3.20 --kube-context gonalysis -n gonalysis --create-namespace \
  -f k8s/redis-values.yaml --wait
kubectl --context gonalysis -n gonalysis apply -f k8s/app.yaml
kubectl --context gonalysis -n gonalysis rollout status deployment/gonalysis
kubectl --context gonalysis -n gonalysis get pods,ingress,hpa
curl -i "http://$(minikube -p gonalysis ip)/analyze"
```

After Go changes, rebuild and reload the image, then run
`kubectl --context gonalysis -n gonalysis rollout restart deployment/gonalysis`.
Pause the cluster with `minikube stop -p gonalysis`.

### Monitoring

```sh
helm upgrade --install prometheus prometheus \
  --repo https://prometheus-community.github.io/helm-charts --version 31.3.1 \
  --kube-context gonalysis -n monitoring --create-namespace \
  -f monitoring/prometheus.yaml --wait
kubectl --context gonalysis -n monitoring create configmap gonalysis-dashboards \
  --from-file=monitoring/dashboards/ --dry-run=client -o yaml | \
  kubectl --context gonalysis -n monitoring apply -f -
helm upgrade --install grafana grafana \
  --repo https://grafana-community.github.io/helm-charts --version 15.5.0 \
  --kube-context gonalysis -n monitoring -f monitoring/grafana.yaml --wait
```

Sign in to [Grafana](http://localhost:3000) as `admin` with the password
printed below. Open **Dashboards > Gonalysis** for traffic, latency,
anomalies, cache activity and autoscaling.

```sh
kubectl --context gonalysis -n monitoring get secret grafana \
  -o jsonpath='{.data.admin-password}' | base64 --decode && echo
kubectl --context gonalysis -n monitoring port-forward svc/grafana 3000:80
```

Prometheus scrapes each pod every 5 seconds. More than 5 anomalous samples
in a minute trigger a local Alertmanager alert. Run each forward separately.

```sh
kubectl --context gonalysis -n monitoring port-forward svc/prometheus-server 9090:80
kubectl --context gonalysis -n monitoring port-forward svc/prometheus-alertmanager 9093:9093
```

## Verification

Choose one accuracy check and stop other traffic. It replaces the sample window.

```sh
python3 scripts/check_analytics.py                                  # Local
python3 scripts/check_analytics.py "$(minikube -p gonalysis ip):80"  # Minikube
```

For load tests, install Locust with Python 3.11+ and choose a target.

```sh
python3 -m venv .venv
.venv/bin/python -m pip install -r loadtest/requirements.txt

# Local service, 1000 RPS target
.venv/bin/locust -f loadtest/locustfile.py -H http://localhost:8080 \
  --headless --reset-stats -u 100 -r 25 -t 34s --tags ingest

# Minikube, 500 RPS for 5 minutes followed by 1050 RPS for 1 minute
bash loadtest/run.sh
```

The [Minikube script](loadtest/run.sh) saves Locust results, scaling logs
and read probes under `loadtest/results/`. The sustained run reached
494.18 RPS (8 ms p95, 3 timeouts) and scaled from 2 to 4 replicas.
The separate peak run reached 1051.17 RPS (15 ms p95, no failures).

### Local cache comparison

Stop Compose first. With Go 1.22+ and Redis, run each server in a separate
terminal, then run the checks with no other traffic.

```sh
redis-server redis.conf --port 6380
REDIS_ADDR=127.0.0.1:6380 HTTP_ADDR=127.0.0.1:8080 go run .
REDIS_ADDR=127.0.0.1:6380 HTTP_ADDR=127.0.0.1:8081 CACHE_ENABLED=false go run .
```

```sh
python3 scripts/check_analytics.py
python3 scripts/compare_cache.py
```

For CPU and memory profiling, start one Go process with `PPROF_ENABLED=true`
and open [pprof](http://127.0.0.1:6060/debug/pprof/).

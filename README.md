# Gonalysis

Gonalysis is a Go HTTP service for simulated CPU and request rate measurements.
It forecasts the next sample with a rolling mean and flags anomalies using
the previous 50 events. All replicas share one stream in Redis.

Run commands from the repository root. Choose the setup that fits your goal.

- [Docker Compose](#run-with-docker-compose) starts the API and Redis with a single command.
- [Direct host setup](#run-directly-on-the-host) supports [cache comparisons](#cache-comparison) and [Go profiling](#cpu-and-allocation-profiles).
- [Minikube](#deploy-to-minikube) adds NGINX Ingress, [monitoring](#monitoring-in-minikube) and [autoscaling under load](#ingress-and-autoscaling).

## How it works

1. A Go [HTTP handler](main.go) validates each `POST /metrics` sample.
   A [Redis transaction](redis.go) appends it, trims the history, invalidates
   the cache and returns a snapshot for that request.
2. The handler sends the snapshot over a channel to an [analytics goroutine](analytics.go)
   in the same process. It computes the CPU and RPS forecasts and checks
   each value for an anomaly. The handler waits for the result before replying.
3. `GET /analyze` reads the cached result or recomputes it from Redis.
   [Prometheus metrics](metrics.go) count an anomalous submission once,
   even when both values are flagged or clients read the result repeatedly.

The Kubernetes setup scales the Go pods. Redis runs as a single instance.
Its restart clears the window, and the data endpoints are unavailable while
it is offline. This setup is intended for local experiments.

## Run with Docker Compose

Use Docker with the Compose plugin and keep host port 8080 free.
The following commands were tested with Docker 29.9.1 and Compose 5.6.0.

```sh
docker compose up --build -d --wait
docker compose ps
docker image ls gonalysis:local
curl -i http://localhost:8080/ready
```

The multi-stage build uses Go 1.26 and copies only the static binary into
the runtime image (22.68 MB in the tested build). The service runs as UID
10001. Compose publishes the API on `127.0.0.1:8080` and keeps Redis
at `redis:6379` inside the Compose network.

Once `/ready` returns HTTP 200, [submit a sample](#try-the-service) or
[check forecast accuracy](#check-forecast-accuracy). After testing, stop
the containers and remove their temporary data.

```sh
docker compose down --volumes
```

## Run directly on the host

Use Go 1.22 or newer and Redis (tested with Go 1.26.9 and Redis 8.10.2).
Stop the Compose setup first to free port 8080. Start a dedicated Redis on
port 6380 to keep test data separate from any server on the default port.

```sh
redis-server redis.conf --port 6380
```

In a second terminal, start the Go service from the repository root.

```sh
REDIS_ADDR=127.0.0.1:6380 HTTP_ADDR=127.0.0.1:8080 go run .
```

## Try the service

With either setup running, check the service and submit a sample.

```sh
curl -i http://localhost:8080/health
curl -i http://localhost:8080/metrics \
  -H 'Content-Type: application/json' \
  -d '{"timestamp":1735689600,"cpu":45.7,"rps":850}'
curl -i http://localhost:8080/analyze
```

With an empty history, the first prediction matches the submitted values.
See the [HTTP API](#http-api) for validation rules and the
[analytics example](#analytics) for the full response.

## Deploy to Minikube

The local Kubernetes setup uses Docker on Linux, Minikube 1.39.0,
kubectl 1.37.0 and Helm 3.19.4. Run these commands from the repository root.
The profile and application namespace are both named `gonalysis`. The host
must have room for a cluster with 4 CPUs and 6144 MB of memory, and must
be able to reach the Minikube IP directly.
The first setup downloads the images and Helm charts. No registry push is needed.

```sh
export PATH="$HOME/.local/bin:$PATH"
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
```

The Bitnami chart runs a single Redis Deployment with ephemeral storage.
The application reads its Redis password from the Helm-generated Secret and
its connection address and cache setting from a ConfigMap. Each Go pod requests
85 millicores of CPU. The HPA targets 70% of that request on average and
keeps 2 to 5 replicas. Its scale-down stabilization window is 60 seconds.
During shutdown each pod waits 5 seconds for Ingress to update its endpoints.

Check the deployment and send samples through NGINX Ingress. CPU readings
can take a minute to appear after startup. Run the synthetic check without
other traffic because it replaces the samples in the rolling window.

```sh
kubectl --context gonalysis -n gonalysis get pods,svc,ingress,hpa
kubectl --context gonalysis -n gonalysis wait --for=condition=ScalingActive hpa/gonalysis --timeout=180s
kubectl --context gonalysis -n gonalysis top pods
address=$(minikube -p gonalysis ip)
python3 scripts/check_analytics.py "$address:80"
curl -fsS "http://$address/analyze"
```

Ingress routes `/metrics` and `/analyze`. A scrape through Ingress returns
the counters of one replica. For load tests, use `-H "http://$address"` in
the Locust commands below.

After Go changes, repeat the Docker build and image load commands, then run
`kubectl --context gonalysis -n gonalysis rollout restart deployment/gonalysis`.
Use `minikube stop -p gonalysis` to pause the cluster and
`minikube start -p gonalysis` to resume it.

## Monitoring in Minikube

After deploying the application, install the monitoring stack in the same
cluster. Prometheus discovers each running Go pod by label and scrapes its
HTTP port every 5 seconds. It keeps two days of data on a 2 GiB volume.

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
kubectl --context gonalysis -n monitoring get pods
```

Open Grafana at [localhost:3000](http://localhost:3000) using the following
port forward. Sign in as `admin` with the password printed by the first command.
Keep this password out of screenshots and logs.

```sh
kubectl --context gonalysis -n monitoring get secret grafana \
  -o jsonpath='{.data.admin-password}' | base64 --decode && echo
kubectl --context gonalysis -n monitoring port-forward svc/grafana 3000:80
```

Under **Dashboards > Gonalysis**, the three dashboards refresh every 5 seconds.

| Dashboard              | Measurements                                              |
|------------------------|-----------------------------------------------------------|
| Traffic and latency    | RPS by pod, successful requests, p50, p95 and p99 latency |
| Anomalies and cache    | Anomaly count and percentage, cache hits and misses       |
| Kubernetes autoscaling | Available and desired replicas, CPU and HPA target        |

To inspect the Prometheus targets and Alertmanager alerts, run each port
forward in a separate terminal.

```sh
kubectl --context gonalysis -n monitoring port-forward svc/prometheus-server 9090:80
kubectl --context gonalysis -n monitoring port-forward svc/prometheus-alertmanager 9093:9093
```

At [Prometheus](http://localhost:9090/targets), check that the `gonalysis`
job has one healthy target per replica. The `GonalysisHighAnomalyRate` rule
fires when the estimated number of anomalous samples across all replicas
exceeds 5 in the last minute. Alerts appear in the local
[Alertmanager UI](http://localhost:9093) without sending external notifications.

After [setting up Locust](#set-up-locust), submit a sample so the first
analysis read has data. Run a short mix of spikes and analysis reads through
Ingress. Watch Alertmanager during the run, then allow about a minute for
the spikes to leave the alert window.

```sh
host="http://$(minikube -p gonalysis ip)"
curl -fsS "$host/metrics" -H 'Content-Type: application/json' \
  -d '{"timestamp":1735689600,"cpu":45.7,"rps":850}'
.venv/bin/locust -f loadtest/locustfile.py -H "$host" \
  --headless -u 15 -r 15 -t 35s --tags spikes analysis
```

## Shared state and caching

| Variable         | Default          | Purpose                                      |
|------------------|------------------|----------------------------------------------|
| `HTTP_ADDR`      | `:8080`          | HTTP listen address                          |
| `REDIS_ADDR`     | `localhost:6379` | Redis host and port                          |
| `REDIS_PASSWORD` | Empty            | Password for the default Redis user          |
| `CACHE_ENABLED`  | `true`           | Set to `false` to bypass the analysis cache  |
| `PPROF_ENABLED`  | `false`          | Set to `true` for local profiling            |

To compare cached and uncached results, keep the [direct host setup](#run-directly-on-the-host)
running. Start a second instance in another terminal using the same Redis server.
Read both endpoints from a separate shell.

```sh
REDIS_ADDR=127.0.0.1:6380 HTTP_ADDR=127.0.0.1:8081 CACHE_ENABLED=false go run .
```

```sh
curl http://localhost:8080/analyze
curl http://localhost:8081/analyze
```

Redis stores up to 51 samples in `gonalysis:samples` so Go can compare the
newest event with 50 earlier events. Each write invalidates the previous
result and increments `gonalysis:version`. Go caches the new analysis for
60 seconds only if that version is still current. A cache miss triggers
recalculation from the shared history. Disabling the cache keeps this history.

The local Redis configuration sets a 64 MiB memory limit and uses
`volatile-lru` to evict expiring results while retaining the sample window.
Restarting Go preserves the window. Restarting this nonpersistent Redis
instance clears it.

## HTTP API

- `GET /health` returns HTTP 200 with `{"status":"ok"}`.
- `GET /ready` returns HTTP 200 if Redis responds to a ping and HTTP 503 otherwise.
- `POST /metrics` accepts one JSON object and returns HTTP 200 with the validated sample.
- `GET /metrics` exposes Prometheus metrics.
- `GET /analyze` returns HTTP 204 before the first sample, then HTTP 200 with the latest analysis.

All three fields are required.

| Field       | Meaning                       | Accepted values        |
|-------------|-------------------------------|------------------------|
| `timestamp` | Unix timestamp in seconds     | Positive integer       |
| `cpu`       | CPU utilization as a percent  | Number from 0 to 100   |
| `rps`       | Requests per second           | Nonnegative number     |

Invalid JSON or field values return HTTP 400. Bodies larger than 4096 bytes
return HTTP 413. If Redis is unavailable, the data endpoints return HTTP 503.
The health endpoint checks the Go process only.

## Analytics

After the example request with an empty Redis history, `GET /analyze` returns

```json
{
  "timestamp": 1735689600,
  "samples": 1,
  "cpu": {"prediction": 45.7, "anomaly": false},
  "rps": {"prediction": 850, "anomaly": false}
}
```

Redis orders events by insertion time. Each prediction is the mean of
the latest 50 values, including the current sample. During warm-up it uses all
available samples.

Starting with event 51, the server checks CPU and RPS independently against the
previous 50 values. It flags the current value when its distance from the mean
exceeds two population standard deviations. If the previous values were all
identical, any change is flagged. Flagged values still enter the window.

## Check forecast accuracy

Run the service locally without other traffic. The following command uses
Python 3 and its standard library to submit synthetic samples.

```sh
python3 scripts/check_analytics.py
```

The script fills the window with 50 samples and evaluates 1000 more, including
10 injected spikes. It compares each prediction with the next observed value.
Accuracy is `100 * (1 - sum(abs(prediction - actual)) / sum(actual))` for each
metric. A normal event counts as a false positive if either metric is flagged.

With seed 42, the host, Compose and Minikube runs produced the same results.

```text
CPU forecast accuracy: 93.91%
RPS forecast accuracy: 94.58%
Detected spikes: 10/10
False positives: 93/990 (9.39%)
```

These figures describe the generated stream. Accuracy and false positives
depend on the distribution of the input data.

## Prometheus metrics

Run `curl -s http://localhost:8080/metrics | grep '^gonalysis_'` to inspect
the application metrics. Request counts and durations cover `POST /metrics`
and `GET /analyze` only. Health checks and scrapes are excluded.

| Metric                                    | Description                                     |
|-------------------------------------------|-------------------------------------------------|
| `gonalysis_http_requests_total`           | Requests by route and HTTP status code          |
| `gonalysis_http_request_duration_seconds` | Latency histogram by route                      |
| `gonalysis_anomalies_total`               | Samples flagged for CPU, RPS or both            |
| `gonalysis_cache_lookups_total`           | Analysis cache lookups by result (hit or miss)  |

Use `sum(rate(gonalysis_http_requests_total[1m]))` for service RPS and
`sum(increase(gonalysis_anomalies_total[1m]))` for anomalies per minute.
The RPS value inside a submitted sample is simulated device data.

## Set up Locust

For both local and Minikube load tests, install Locust in a virtual
environment. Use Python 3.11 or newer with `venv` and pip (tested on 3.12.3).

```sh
python3 -m venv .venv
.venv/bin/python -m pip install -r loadtest/requirements.txt
mkdir -p loadtest/results
```

## Local load tests

Start the service on port 8080 via Compose or directly on the host.
Each user targets 10 requests per second. These short ingestion runs target
500 and 1000 RPS. Locust resets statistics once all users have started.

```sh
.venv/bin/locust -f loadtest/locustfile.py -H http://localhost:8080 \
  --headless --reset-stats -u 50 -r 25 -t 32s --csv loadtest/results/local500 --tags ingest
.venv/bin/locust -f loadtest/locustfile.py -H http://localhost:8080 \
  --headless --reset-stats -u 100 -r 25 -t 34s --csv loadtest/results/local1000 --tags ingest
```

Use `--tags spikes` to inject a CPU and RPS spike every 100th submission.
Use `--tags analysis` to benchmark reads after submitting at least one sample.
Select one tag per run for isolated measurements. Check the request rate,
failure count and 95th percentile latency in milliseconds in the Locust
summary. CSV output under `loadtest/results/` is ignored by Git.

### Preliminary local baseline

Locust 2.48.0 sent samples directly to one Go process with local Redis and
caching enabled. Each run measured about 31 seconds after ramp-up.

| Target RPS | Measured RPS | Requests | Failures | p95 latency |
|-----------:|-------------:|---------:|---------:|------------:|
|        500 |       501.50 |    15450 |        0 |        7 ms |
|       1000 |      1002.92 |    30900 |        0 |       12 ms |

Neither ingestion run raised an anomaly. In a separate run with 990 samples
and 9 injected spikes, the anomaly counter increased by 9. The next 490
analysis reads all hit the cache and left the anomaly counter unchanged.

## Performance checks

### Ingress and autoscaling

Start with two ready replicas and no other application traffic. After
[installing Locust](#set-up-locust), open the Grafana dashboards and run
the following commands with Minikube and kubectl on your PATH.

```sh
kubectl --context gonalysis -n gonalysis get deployment,hpa
bash loadtest/run.sh
```

The [script](loadtest/run.sh) runs two ingestion stages through NGINX
Ingress. The first targets 500 RPS for 5 minutes. The second uses 105 users
at 10 requests per second for 1 minute to offer 5% headroom above 1000 RPS.
Locust reports achieved throughput after ramp-up.

Each run creates a timestamped directory under `loadtest/results/`. It contains
Locust logs and CSVs, HPA and pod resource readings, and status codes from a
separate `GET /analyze` probe approximately once per second. Locust latency
includes the network and Ingress. Grafana's latency panels measure time
inside the Go handlers. If Locust reports failed requests, the script finishes
both stages, saves the results and exits with a nonzero status.

The final Minikube run used 4 CPUs, 6144 MB of memory and the 85m CPU
request per replica. Locust measured the following results through Ingress.

| Stage     | Users | Measured RPS | Requests | Failures | p95 latency |
|-----------|------:|-------------:|---------:|---------:|------------:|
| Sustained |    50 |       494.18 |   149153 |        3 |        8 ms |
| Peak      |   105 |      1051.17 |    64971 |        0 |       15 ms |

The HPA scaled from 2 to 4 ready replicas during the sustained stage.
Three submissions timed out after 60 seconds around scale-up. Their cause
was not established. The client averaged slightly below 500 RPS over the
full stage. All 345 independent read probes returned HTTP 200 across the
two stages. The peak stage started separately after the timeouts stopped
the initial script. The script now retains failures and continues.

At 45m per pod the first five-minute trial reached 500.15 RPS but used
all 5 replicas. At 95m the service settled at 3 replicas. The final 85m
setting leaves room for one more replica at the sustained load.

After the load stopped, the deployment returned to 2 ready replicas.
Redis used 1.31 MiB of its 64 MiB limit, with no evictions or rejected
connections. During a separate rolling restart with the 5-second preStop
delay, all 120 read probes returned HTTP 200. The slowest took 32.52 ms.

### Cache comparison

Start the two local Go instances described under **Shared state and caching**
on ports 8080 (cache enabled) and 8081 (cache disabled) with the same Redis.
Fill the window, then keep it unchanged during the comparison.

```sh
python3 scripts/check_analytics.py
python3 scripts/compare_cache.py
```

The script alternates the order of the two requests on persistent connections.
It discards 100 warm-up pairs, times 5000 reads per instance and checks that
the responses match. The reported improvement is the reduction in mean
end-to-end latency for repeated reads of a full window.

Across three local trials with 15000 timed reads per configuration, mean
latency fell from 257.72 to 179.60 microseconds with caching enabled (30.31%).
Each trial returned identical analytics from both instances. These numbers
apply to repeated reads without concurrent writes. New samples invalidate
the cached result.

### CPU and allocation profiles

Keep the [host Redis instance](#run-directly-on-the-host) running and stop
the local Gonalysis instances. Profiling is off by default and binds only to
`127.0.0.1:6060` when enabled.

```sh
REDIS_ADDR=127.0.0.1:6380 HTTP_ADDR=127.0.0.1:8080 PPROF_ENABLED=true go run .
```

Start the [1000 RPS ingestion test](#local-load-tests) in another terminal.
While it runs, capture the profiles and inspect cumulative costs.

```sh
mkdir -p loadtest/results
curl -fsS 'http://127.0.0.1:6060/debug/pprof/profile?seconds=20' -o loadtest/results/cpu.pprof
curl -fsS http://127.0.0.1:6060/debug/pprof/allocs -o loadtest/results/allocs.pprof
go tool pprof -top -cum loadtest/results/cpu.pprof
go tool pprof -top -cum loadtest/results/allocs.pprof
```

In the initial profile, JSON decoding accounted for 33.82% of CPU samples.
The service now decodes each window of up to 51 Redis entries in one batch
using the existing storage format. Two local runs at about 1000 RPS each completed
23900 measured submissions without failures. Sampled CPU time in the
20-second profiles fell from 5.44 to 4.92 seconds. The allocation profiles
estimated 578.65 MB before and 435.75 MB after the change. These figures
measure cumulative allocations, separate from the live memory footprint.

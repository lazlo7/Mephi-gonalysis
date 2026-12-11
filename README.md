# Gonalysis

Gonalysis is a Go HTTP service for simulated CPU and request rate measurements.
It forecasts the next sample and detects anomalies using the last 50 events.

## Run locally

Use Go 1.22 or newer and Redis. Start a dedicated Redis instance from the
repository root if you don't already have one for this project.

```sh
redis-server redis.conf
```

In a second terminal, start the Go service from the repository root.

```sh
go run .
```

In another terminal, check the service and submit a sample.

```sh
curl -i http://localhost:8080/health
curl -i http://localhost:8080/metrics \
  -H 'Content-Type: application/json' \
  -d '{"timestamp":1735689600,"cpu":45.7,"rps":850}'
curl -i http://localhost:8080/analyze
```

## Shared state and caching

| Variable         | Default          | Purpose                                      |
|------------------|------------------|----------------------------------------------|
| `HTTP_ADDR`      | `:8080`          | HTTP listen address                          |
| `REDIS_ADDR`     | `localhost:6379` | Redis host and port                          |
| `REDIS_PASSWORD` | Empty            | Password for the default Redis user          |
| `CACHE_ENABLED`  | `true`           | Set to `false` to bypass the analysis cache  |

All instances connected to the same Redis server share one stream. To compare
the cached and uncached results, start another instance and read both endpoints.

```sh
HTTP_ADDR=:8081 CACHE_ENABLED=false go run .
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

The local Redis configuration sets a 64 MB memory limit and uses
`volatile-lru` to evict expiring results while retaining the sample window.
Restarting Go preserves the window. Restarting this nonpersistent Redis
instance clears it.

## HTTP API

- `GET /health` returns HTTP 200 with `{"status":"ok"}`.
- `POST /metrics` accepts one JSON object and returns HTTP 200 with the validated sample.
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

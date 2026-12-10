# Gonalysis

Gonalysis is a Go HTTP service for simulated CPU and request rate measurements.
It forecasts the next sample and detects anomalies using the last 50 events.

## Run locally

Use Go 1.22 or newer. From the repository root, run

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
return HTTP 413.

## Analytics

After the example request on a fresh server, `GET /analyze` returns

```json
{
  "timestamp": 1735689600,
  "samples": 1,
  "cpu": {"prediction": 45.7, "anomaly": false},
  "rps": {"prediction": 850, "anomaly": false}
}
```

The server processes events in arrival order. Each prediction is the mean of
the latest 50 values, including the current sample. During warm-up it uses all
available samples. The window lives in memory and resets on restart.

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

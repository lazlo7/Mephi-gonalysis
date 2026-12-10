# Gonalysis

Gonalysis is a Go HTTP service for simulated CPU and request rate measurements.
It currently validates and returns each sample without storing it.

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
```

## HTTP API

- `GET /health` returns HTTP 200 with `{"status":"ok"}`.
- `POST /metrics` accepts one JSON object and returns HTTP 200 with the validated sample.

All three fields are required.

| Field       | Meaning                       | Accepted values        |
|-------------|-------------------------------|------------------------|
| `timestamp` | Unix timestamp in seconds     | Positive integer       |
| `cpu`       | CPU utilization as a percent  | Number from 0 to 100   |
| `rps`       | Requests per second           | Nonnegative number     |

Invalid JSON or field values return HTTP 400. Bodies larger than 4096 bytes
return HTTP 413.

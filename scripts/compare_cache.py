"""Compare two local instances using the same full, stationary Redis window."""

import json
import statistics
from http.client import HTTPConnection
from time import perf_counter_ns


def read(client):
    start = perf_counter_ns()
    client.request("GET", "/analyze")
    response = client.getresponse()
    body = response.read()
    elapsed = (perf_counter_ns() - start) / 1000
    if response.status != 200:
        raise RuntimeError(f"GET /analyze returned {response.status}")
    return body, elapsed


def main():
    cached = HTTPConnection("127.0.0.1", 8080, timeout=5)
    uncached = HTTPConnection("127.0.0.1", 8081, timeout=5)
    expected, _ = read(cached)
    if json.loads(expected)["samples"] != 50:
        raise RuntimeError("Fill the window with scripts/check_analytics.py first")

    times = {cached: [], uncached: []}
    for i in range(5100):
        order = (cached, uncached) if i % 2 == 0 else (uncached, cached)
        for client in order:
            body, elapsed = read(client)
            if body != expected:
                raise RuntimeError("Analysis changed. Stop other traffic and check Redis settings.")
            if i >= 100:
                times[client].append(elapsed)

    for client, label in [(uncached, "Uncached"), (cached, "Cached")]:
        client.close()
        values = times[client]
        p95 = statistics.quantiles(values, n=100)[94]
        print(f"{label} reads={len(values)} mean={statistics.mean(values):.2f} us p95={p95:.2f} us")
    improvement = 1 - statistics.mean(times[cached]) / statistics.mean(times[uncached])
    print(f"Mean latency reduction: {improvement:.2%}")


if __name__ == "__main__":
    main()

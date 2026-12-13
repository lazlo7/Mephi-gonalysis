"""Measure one-step forecast accuracy and anomaly detection on a local server."""

import json
import random
import sys
from http.client import HTTPConnection


def send(connection, method, path, sample=None):
    body = json.dumps(sample) if sample else None
    connection.request(method, path, body, {"Content-Type": "application/json"})
    response = connection.getresponse()
    data = response.read()
    if response.status != 200:
        raise RuntimeError(f"{path} returned {response.status}: {data!r}")
    return json.loads(data)


def main():
    rng = random.Random(42)
    address = sys.argv[1] if len(sys.argv) > 1 else "localhost:8080"
    connection = HTTPConnection(address, timeout=5)
    errors = {"cpu": 0, "rps": 0}
    totals = {"cpu": 0, "rps": 0}
    spikes = detected = normal = false_positives = 0

    # Fill the window before evaluating the next 1000 events.
    for i in range(-50, 1000):
        sample = {
            "timestamp": 1735689600 + i,
            "cpu": rng.gauss(45, 3),
            "rps": rng.gauss(850, 50),
        }
        spike = i >= 0 and i % 100 == 99
        if spike:
            if i % 200 == 99:
                sample["cpu"] = 95
            else:
                sample["rps"] = 1800

        if i >= 0:
            for key in totals:
                errors[key] += abs(latest[key]["prediction"] - sample[key])
                totals[key] += sample[key]

        send(connection, "POST", "/metrics", sample)
        latest = send(connection, "GET", "/analyze")
        if latest["timestamp"] != sample["timestamp"]:
            raise RuntimeError("Unexpected sample. Run without other traffic.")
        if i < 0:
            continue

        flagged = latest["cpu"]["anomaly"] or latest["rps"]["anomaly"]
        if spike:
            spikes += 1
            detected += flagged
        else:
            normal += 1
            false_positives += flagged

    connection.close()
    for key in totals:
        accuracy = 1 - errors[key] / totals[key]
        print(f"{key.upper()} forecast accuracy: {accuracy:.2%}")
    print(f"Detected spikes: {detected}/{spikes}")
    print(f"False positives: {false_positives}/{normal} ({false_positives / normal:.2%})")


if __name__ == "__main__":
    main()

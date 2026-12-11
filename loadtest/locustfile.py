import time
from itertools import count

from locust import FastHttpUser, constant_throughput, tag, task


sequence = count(1)


class MetricUser(FastHttpUser):
    wait_time = constant_throughput(10)

    def submit(self, n, spike=False):
        sample = {
            "timestamp": int(time.time()),
            "cpu": 95 if spike else 44 + n % 3,
            "rps": 1800 if spike else 830 + 10 * (n % 5),
        }
        self.client.post("/metrics", json=sample)

    @tag("ingest")
    @task
    def ingest(self):
        self.submit(next(sequence))

    @tag("spikes")
    @task
    def inject_spikes(self):
        n = next(sequence)
        self.submit(n, spike=n % 100 == 0)

    @tag("analysis")
    @task
    def read_analysis(self):
        with self.client.get("/analyze", catch_response=True) as response:
            if response.status_code == 204:
                response.failure("Submit a sample before testing analysis reads")

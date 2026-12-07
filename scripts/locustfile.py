from datetime import datetime, timezone
from random import randint

from locust import FastHttpUser, constant_throughput, task


class Device(FastHttpUser):
    wait_time = constant_throughput(5)

    @task
    def send_sample(self):
        value = 240 if randint(1, 25) == 1 else randint(98, 102)
        self.client.post("/ingest", json={
            "timestamp": datetime.now(timezone.utc).isoformat(),
            "cpu": 45,
            "rps": value,
        })

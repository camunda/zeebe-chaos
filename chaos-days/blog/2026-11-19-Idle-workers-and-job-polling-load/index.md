---
layout: posts
title:  "Idle job workers and job polling load"
date:   2026-11-19
categories:
  - chaos_experiment
  - performance
tags:
  - performance
  - availability
authors:
  - zell
  - jon
---

# Chaos Day Summary

Job workers that poll for job types without work are easy to end up with: one worker deployment per capability, many replicas, or job types that are rarely used. Each of them keeps sending `ActivateJobs` requests. Today Jon and I measured what such idle workers cost a cluster, whether it matters if they share a job type, and how REST long polling, gRPC long polling and gRPC job streaming compare.

<!--truncate-->

**TL;DR;**

- **Idle workers add load exactly as the math says.** Every idle worker sends one `ActivateJobs` request per long poll request timeout: N / 10 per second with the default 10 seconds (200 workers: +20 per second), about N per second with 1 second (400 workers: about 340 per second).
- **The broker multiplies it by the partition count.** One gateway request becomes one `JOB_BATCH ACTIVATE` command per partition, and each command writes a command and an event to the log. With three partitions, 400 idle workers at 1 second caused about 1,030 broker commands and about 2,000 extra records per second.
- **Same or different job types make no difference.** Idle requests are not aggregated per job type on the gateway.
- **No throughput loss in any arm where the gateway survived.** The cost shows in CPU, latency and dropped requests: at 400 idle workers and 1 second, the brokers used 4.5 to 5.6 cores instead of about 2.3, and REST was the only protocol with a latency impact (job activation p99 2.2 s against 0.7 s).
- **Our default load test gateway (0.45 CPU, 1 GiB) is too small for this.** It crash-looped with `OutOfMemoryError` on REST with 1000 idle workers (10 s) and 200 idle workers (1 s). A 2 CPU, 2 GiB gateway held 400 idle workers at 1 s on both protocols.
- **Job streaming removes the overhead.** With 400 idle streaming workers there were no extra activations, no extra records and no extra CPU, and streaming had the best latency of all arms.

## Chaos Experiment

The hypothesis:

- Idle workers put more load on the system and cause a throughput drop or throttling.
- The problem is worse with different job types. Workers on the same job type might do better, because the gateway might aggregate their requests.

### Setup

All clusters ran the same setup, created with our [load test setup](https://github.com/camunda/camunda/tree/main/load-tests/setup) for 8.7 (`stable-87`):

- Camunda 8.7.44, 3 brokers (4 CPU, 4 GiB), 3 partitions, replication factor 3.
- A standalone gateway with 2 replicas, 450m CPU and 1 GiB each (our load test default). The reproduction arms used 2 CPU and 2 GiB per gateway.
- No secondary storage (no Elasticsearch, no Optimize), because we wanted to measure the primary storage only. No k6.
- The [`realistic` scenario](https://github.com/camunda/camunda/blob/main/load-tests/setup/scenarios/load-tester-values-realistic-benchmark.yaml) (bank dispute handling, 6 real job types, workers with capacity 30, 500m CPU and 512Mi). The starter creates 1 root process instance per second. Each root instance calls a refunding process for each of its 50 dispute positions (a multi-instance call activity), so the cluster completes about 51 process instances per second. This is the "PI/s" in all tables.

**Idle workers** are additional load tester worker deployments on job types that never get a job (`idle-job-type-NNN`), with capacity 30, default threads and INFO logging:

- **Different job types:** one deployment per idle worker, each with its own job type.
- **Same job type:** one deployment with N replicas on `idle-job-type`.
- **Sizing:** the 10 second arms (except Exp8) and the 1 second round with 200 idle workers used 500m CPU and 512Mi (requests equal limits), like the real workers. Exp8 and the 400 worker arms used 20m CPU and 256Mi requests with 250m CPU and 512Mi limits, to fit 1000 pods into the cluster. Idle workers do no work, so we do not expect the sizing to change their request rate, but compare those arms against their own expectation.

Example for 200 different job types (`idle-002` to `idle-200` follow the same pattern), passed to the load test chart as an extra values file:

```yaml
load-tester:
  workers:
    idle-001: {replicas: 1, capacity: 30, jobType: idle-job-type-001, logLevel: INFO, resources: {requests: {cpu: 500m, memory: 512Mi}, limits: {cpu: 500m, memory: 512Mi}}}
```

And for 1000 workers on the same job type:

```yaml
load-tester:
  workers:
    idle: {replicas: 1000, capacity: 30, jobType: idle-job-type, logLevel: INFO, resources: {requests: {cpu: 20m, memory: 256Mi}, limits: {cpu: 250m, memory: 512Mi}}}
```

**Protocols** were set on all workers, real and idle, with environment variables. The starter stays on gRPC, as our 8.7 setup pins it there.

| Protocol | Environment variables |
| --- | --- |
| REST long poll | `CAMUNDA_CLIENT_PREFER_REST_OVER_GRPC=true`, `CAMUNDA_CLIENT_WORKER_DEFAULTS_STREAM_ENABLED=false` |
| gRPC long poll | `CAMUNDA_CLIENT_WORKER_DEFAULTS_STREAM_ENABLED=false` |
| gRPC streaming | none (streaming is the load tester default) |

**Long poll request timeout:** the Java client default of 10 seconds. The second round set `CAMUNDA_CLIENT_WORKER_DEFAULTS_REQUEST_TIMEOUT=PT1S` on all workers, real and idle, to raise the request rate per worker tenfold.

**Arms of the 10 second round:**

| Arm | Idle workers | Job types | Protocol |
| --- | --- | --- | --- |
| Baseline REST long poll | 0 | n/a | REST long poll |
| Baseline gRPC long poll | 0 | n/a | gRPC long poll |
| Baseline gRPC streaming | 0 | n/a | gRPC streaming |
| Exp1 | 10 | different | REST long poll |
| Exp2 | 50 | different | REST long poll |
| Exp3 | 50 | same | REST long poll |
| Exp4 | 50 | different | gRPC streaming |
| Exp5 | 50 | same | gRPC streaming |
| Exp6 | 200 | different | REST long poll |
| Exp7 | 200 | different | gRPC long poll |
| Exp8 | 1000 | same | REST long poll (small idle worker sizing) |

**Arms of the 1 second round:** a REST and a gRPC long poll baseline, and 200 idle workers on different job types with REST and with gRPC long polling.

**Reproduction arms:** 400 idle workers on the same job type with a 1 second timeout and a 2 CPU, 2 GiB gateway (2 replicas), once each with REST long polling, gRPC long polling and gRPC streaming. The goal was a polling rate like the production-like cluster described [below](#comparison-with-a-production-like-cluster).

### Expected

We expected the idle workers to add `ActivateJobs` requests in proportion to their number and the inverse of the request timeout. Whether that would cost throughput, and whether the same job type would be cheaper, was the open question.

### Actual

#### The math of idle polling

An idle long poll request stays open on the gateway until the request timeout, then returns empty. The worker sends the next one after its poll interval (100 ms by default in the Java client). So each idle worker sends about one request per `requestTimeout + pollInterval + round trip`:

- 10 second timeout: about N / 10 requests per second. 200 idle workers add about 20 per second.
- 1 second timeout: about N / 1.1 to N / 1.2 per second. 200 idle workers produced 182, 400 idle workers 338 to 342 per second, not 200 and 400.

The gateway tries every partition before it parks a long poll request, so one gateway request becomes one `JOB_BATCH ACTIVATE` command per partition on the brokers. Each command is written to the log together with its event.

```mermaid
flowchart LR
    W["N idle workers"] -- "about N / timeout<br/>ActivateJobs per s" --> G["Gateway"]
    G -- "JOB_BATCH ACTIVATE" --> P1["Partition 1"]
    G -- "JOB_BATCH ACTIVATE" --> P2["Partition 2"]
    G -- "JOB_BATCH ACTIVATE" --> P3["Partition 3"]
    P1 --> R["2 records per command<br/>(command and event)"]
    P2 --> R
    P3 --> R
```

For 400 idle workers at 1 second: about 340 gateway requests per second, about 1,030 broker commands per second, and about 2,000 extra records per second over the three partitions (see the records table below).

In the baselines the ratio between broker commands and gateway requests is higher than 3 (about 4.2). We did not analyze this. Our unverified guess is that long poll requests of the real workers are retried on the partitions when new jobs become available.

#### 10 second round

Window: 30 minute averages ending at about 15:20 CET, so they include the ramp-up. Baseline: the baseline of the same protocol.

| Arm | Idle workers | ActivateJobs/s | Broker CPU (cores, 3 pods) | Gateway CPU (cores, 2 pods) | PI/s completed |
| --- | --- | --- | --- | --- | --- |
| Baseline REST long poll | 0 | 12.8 | 2.46 | 0.46 | 51.0 |
| Exp1 REST, different types | 10 | 13.7 | 2.77 | 0.48 | 51.0 |
| Exp2 REST, different types | 50 | 17.6 | 2.65 | 0.47 | 51.0 |
| Exp3 REST, same type | 50 | 17.7 | 2.47 | 0.44 | 51.0 |
| Exp6 REST, different types | 200 | 32.4 | 2.90 | 0.55 | 51.0 |
| Baseline gRPC long poll | 0 | 12.6 | 2.27 | 0.16 | 51.0 |
| Exp7 gRPC long poll, different types | 200 | 32.3 | 2.56 | 0.17 | 51.0 |
| Baseline gRPC streaming | 0 | 0.8 | 2.40 | 0.13 | 51.0 |
| Exp4 gRPC streaming, different types | 50 | 1.7 | 2.38 | 0.14 | 51.0 |
| Exp5 gRPC streaming, same type | 50 | 1.8 | 2.59 | 0.17 | 51.0 |
| Exp8 REST, same type (small workers) | 1000 | 41.4 (gateways crashing) | 1.53 | 0.51 | 15.5 |

Latency, 30 minute quantiles taken just before the namespaces were deleted:

| Arm | Job activation p50 | Job activation p99 | PI execution p50 | PI execution p99 |
| --- | --- | --- | --- | --- |
| Baseline REST long poll | 0.050 s | 0.68 s | 0.49 s | 3.73 s |
| Exp1 REST, 10 idle | 0.058 s | 0.69 s | 0.53 s | 3.73 s |
| Exp2 REST, 50 idle, different types | 0.050 s | 0.67 s | 0.49 s | 3.72 s |
| Exp3 REST, 50 idle, same type | 0.049 s | 0.66 s | 0.48 s | 3.73 s |
| Exp6 REST, 200 idle | 0.062 s | 0.74 s | 0.59 s | 3.94 s |
| Baseline gRPC long poll | 0.050 s | 0.61 s | 0.47 s | 3.72 s |
| Exp7 gRPC long poll, 200 idle | 0.052 s | 0.64 s | 0.48 s | 3.73 s |
| Baseline gRPC streaming | n/a | 0.08 s | 0.46 s | 1.78 s |
| Exp4 gRPC streaming, 50 idle, different types | n/a | 0.09 s | 0.46 s | 1.77 s |
| Exp5 gRPC streaming, 50 idle, same type | 0.026 s | 0.10 s | 0.46 s | 1.85 s |
| Exp8 REST, 1000 idle (gateways crashing) | 25.8 s | 30 s (histogram cap) | 60 s (histogram cap) | 60 s (histogram cap) |

- **The activation math holds** on REST and on gRPC long poll: about +1 per second with 10 idle workers, +5 with 50, +20 with 200.
- **Same and different job types behave the same:** 17.6 (Exp2) against 17.7 (Exp3) requests per second, with similar CPU and latency. The gateway does not aggregate idle requests per job type.
- **No throughput drop and no latency effect up to 200 idle workers.** Every arm completed 51 PI/s, dropped requests stayed at about 0, and the latencies are flat within noise. Only Exp6 is slightly higher (job activation p99 0.74 s against 0.68 s, PI execution p50 0.59 s against 0.49 s), in line with its higher gateway CPU.
- **REST costs the gateway more than gRPC:** about 0.46 to 0.55 cores on REST against about 0.16 on gRPC for the same request rate. At 200 idle workers the brokers used about 0.4 cores more on REST and 0.3 more on gRPC long poll.
- **Streaming has no polling load** (about 1 to 2 activations per second even with 50 idle workers, no extra CPU) and is faster: job activation p99 about 0.1 s against 0.6 to 0.7 s, PI execution p99 about 1.8 s against 3.7 s.
- **1000 idle workers broke the gateways (Exp8).** Both gateway pods died with `java.lang.OutOfMemoryError: Java heap space` and went into CrashLoopBackOff, 6 restarts each in about 36 minutes. The first OOM came about 10 minutes after the arm started. Throughput fell to about 15 PI/s, and the expected +100 requests per second were never sustained. The latencies at the histogram cap are lower bounds.
- The PI execution p99 of 3.72 to 3.73 s repeats in nearly every long poll arm, which looks like a histogram bucket edge. Small differences at p99 are not meaningful.

#### 1 second round on the small gateway

With a 1 second timeout we expected 200 idle workers to add about 200 requests per second instead of 20.

- **gRPC long poll** (baseline and 200 idle) ran without a gateway restart, at 182 requests per second with 200 idle workers.
- **REST long poll with 200 idle workers** crashed a gateway with `java.lang.OutOfMemoryError: Java heap space` again (6 restarts, CrashLoopBackOff). We deleted the arm, so it is not in the tables below.

Together with Exp8 (about 100 requests per second over REST) this shows that a 450m CPU, 1 GiB gateway is too small for this amount of long poll requests, especially over REST. We did not isolate whether the number of open long polls, the REST connections or the worker capacity of 30 drives the heap growth. That is why the reproduction arms use a 2 CPU, 2 GiB gateway.

#### Reproduction with 400 idle workers

Prediction: 400 idle workers at 1 second produce about 400 gateway requests and about 1,200 broker commands per second.

Window: the last 15 minutes of the run, ending at about 16:00 CET. No arm had a gateway restart in this window. The rows above the reproduction arms are the arms of the earlier rounds that were still running, measured in the same window.

| Arm | Timeout | Gateway ActivateJobs/s | Broker ACTIVATE/s | Broker CPU (cores) | Gateway CPU (cores) | Gateway max memory (MiB) | PI/s | Dropped/s |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Baseline REST | 10 s | 12.7 | 53.6 | 2.42 | 0.50 | 479 | 51.0 | 0 |
| Baseline gRPC | 10 s | 12.5 | 53.4 | 2.28 | 0.17 | 433 | 51.0 | 0 |
| 200 idle REST (different types) | 10 s | 32.2 | 112.6 | 2.90 | 0.55 | 493 | 51.0 | 0 |
| 200 idle gRPC (different types) | 10 s | 32.2 | 113.7 | 2.49 | 0.17 | 429 | 51.0 | 0 |
| Baseline REST | 1 s | 13.2 | 52.8 | 2.23 | 0.43 | 469 | 51.0 | 0 |
| Baseline gRPC | 1 s | 12.7 | 53.6 | 2.47 | 0.13 | 374 | 51.0 | 0 |
| 200 idle gRPC (different types) | 1 s | 182 | 561.5 | 3.77 | 0.28 | 407 | 51.0 | 0 |
| 400 idle REST (same type), 2 CPU gateway | 1 s | 338 | 1022 | 5.63 | 0.98 | 626 | 51.0 | 2.04 |
| 400 idle gRPC poll (same type), 2 CPU gateway | 1 s | 342 | 1039 | 4.51 | 0.39 | 393 | 51.0 | 0.02 |
| 400 idle gRPC streaming (same type), 2 CPU gateway | 1 s | 7.1 | 21.7 | 2.61 | 0.16 | 386 | 51.0 | 0 |

Latency, same window:

| Arm | Timeout | Job activation p50 | Job activation p99 | PI execution p50 | PI execution p99 |
| --- | --- | --- | --- | --- | --- |
| Baseline REST | 10 s | 0.051 s | 0.72 s | 0.53 s | 3.73 s |
| Baseline gRPC | 10 s | 0.049 s | 0.60 s | 0.47 s | 3.72 s |
| 200 idle REST | 10 s | 0.059 s | 0.70 s | 0.56 s | 3.72 s |
| 200 idle gRPC | 10 s | 0.051 s | 0.65 s | 0.48 s | 3.73 s |
| Baseline REST | 1 s | 0.053 s | 12.9 s (unexplained) | 0.57 s | 21.9 s (unexplained) |
| Baseline gRPC | 1 s | 0.053 s | 0.63 s | 0.48 s | 3.73 s |
| 200 idle gRPC | 1 s | 0.070 s | 0.68 s | 0.50 s | 3.73 s |
| 400 idle REST, 2 CPU gateway | 1 s | 0.144 s | 2.21 s | 0.78 s | 4.45 s |
| 400 idle gRPC poll, 2 CPU gateway | 1 s | 0.075 s | 0.70 s | 0.54 s | 3.73 s |
| 400 idle gRPC streaming, 2 CPU gateway | 1 s | 0.025 s | 0.05 s | 0.47 s | 2.10 s |

Records written per partition (records per second, 15 minute rate ending at about 16:00 CET, `zeebe_log_appender_record_appended_total`):

| Arm | Partition 1 | Partition 2 | Partition 3 | Extra over baseline, all partitions |
| --- | --- | --- | --- | --- |
| Baseline REST, 1 s | 2,295 | 2,294 | 2,295 | n/a |
| Baseline gRPC, 1 s | 2,295 | 2,295 | 2,294 | n/a |
| 400 idle REST poll | 2,946 | 2,946 | 2,943 | about 1,950 |
| 400 idle gRPC poll | 2,972 | 2,988 | 3,004 | about 2,080 |
| 400 idle gRPC streaming | 2,331 | 2,332 | 2,332 | about 110 |

- **The prediction holds, minus the poll interval:** about 340 gateway requests and about 1,030 broker commands per second. The factor of 3 is the partition count.
- **Each extra broker command writes two records** (command and event): about 330 to 345 extra commands per partition caused about 650 to 700 extra records per second per partition, about 28 to 30% more than the baseline.
- **Still no throughput loss.** All arms held 51 PI/s. Our cluster has plenty of headroom at this load. On a cluster that runs near its limit, or where one broker leads more than one partition, the extra records and CPU could matter. We did not test this.
- **CPU:** REST used about 1 core on the 2 CPU gateways, gRPC polling about 0.4 and streaming about 0.16. The brokers used about 4.5 (gRPC) to 5.6 (REST) cores against about 2.2 to 2.5 at baseline. With streaming they stayed at the baseline, about half of the polling arms.
- **Latency and drops:** REST was the only arm with a visible effect: job activation p99 2.2 s and about 2 dropped requests per second. gRPC polling stayed at the baseline latency.
- **Gateway memory** peaked at 626 MiB on REST against 393 MiB on gRPC polling, well below the 2 GiB.
- **Streaming removes the overhead completely:** about 7 gateway and 22 broker activations per second, no extra records, no extra CPU, and the best latency (job activation p99 0.05 s, PI execution p99 2.1 s).
- **The REST baseline with 1 s timeout is an outlier.** It shows a job activation p99 of 12.9 s and a PI execution p99 of 21.9 s, although throughput, drops and the gateway are normal. It has no idle workers, so idle polling is not the cause. We did not find the cause (a stale histogram from the start-up phase is possible).

#### Comparison with a production-like cluster

We compared our numbers with a production-like cluster that showed about 1,000 `JOB_BATCH ACTIVATE` commands per second on the brokers. Its gateway metrics showed 100 to 125 `ActivateJobs` requests per second over REST and 210 to 240 over gRPC, so 310 to 365 in total.

- Reading 1,000 broker commands as 1,000 client requests suggests about 10,000 workers at the 10 second default. That overcounts by the partition count.
- 1,000 broker commands are about 330 gateway requests per second with three partitions, which matches the 310 to 365 the gateways report. We did not verify the partition count of that cluster, so the factor of 3 is an inference.
- At the 10 second default the poll interval barely matters, so 310 to 365 requests per second correspond to about 3,100 to 3,700 polling workers, not 10,000.

The sizes differ a lot:

| Component | Production-like cluster | Our load test |
| --- | --- | --- |
| Zeebe broker | 5 CPU, 8 to 9 GB memory | 4 CPU, 4 GiB |
| Zeebe gateway | 2 CPU, 2 GB memory | 0.45 CPU, 1 GiB (2 replicas) |

Our default gateway has about a quarter of the CPU and half of the memory. The OOMs at 1000 idle workers (10 s) and 200 idle workers (1 s) on REST may therefore appear later, or not at all, on the larger gateway, which held 400 idle workers at 1 s on both protocols. We do not know the gateway count of the production-like cluster, which changes the load per gateway.

Our load test connects the workers directly to the gateway (`workers → Kubernetes Service → Zeebe Gateway → Zeebe`), without an ingress or proxy in between.

#### How we measured

All queries run against the Prometheus of our benchmark cluster. Set the rate range to the window of the table (for example `[15m]` or `[30m]`) and `namespace` to the arms you compare.

```promql
# ActivateJobs per second at the gateway, REST
sum by (namespace) (rate(http_server_requests_seconds_count{namespace=~"$ns", uri=~".*jobs/activation.*"}[15m]))

# ActivateJobs per second at the gateway, gRPC
sum by (namespace) (rate(grpc_server_processing_duration_seconds_count{namespace=~"$ns", method=~".*ActivateJobs"}[15m]))

# Completed process instances per second (root and child instances)
sum by (namespace) (rate(zeebe_element_instance_events_total{namespace=~"$ns", action="completed", type="PROCESS"}[15m]))

# Broker CPU (brokers only)
sum by (namespace) (rate(container_cpu_usage_seconds_total{namespace=~"$ns", pod=~"zeebe-[0-9]+", container!=""}[15m]))

# Gateway CPU
sum by (namespace) (rate(container_cpu_usage_seconds_total{namespace=~"$ns", pod=~"zeebe-gateway.*", container!=""}[15m]))

# Dropped requests per second
sum by (namespace) (rate(zeebe_dropped_request_count_total{namespace=~"$ns"}[15m]))

# Records written per partition
sum by (namespace, partition) (rate(zeebe_log_appender_record_appended_total{namespace=~"$ns"}[15m]))
```

A broader pod regex like `.*zeebe.*` for the broker CPU also matches the `zeebe-gateway` pods on 8.7, so filter the broker pods explicitly.

## Not covered

- A long running soak, to see heap and backlog over hours.
- A mix of REST and gRPC workers on the same gateway.
- 1000 idle workers on a 2 CPU, 2 GiB gateway.
- A cross check on 8.10.
- A cluster that runs near its limit, where the extra records and CPU could cost throughput.
- An ingress or proxy between the workers and the gateway.
- The cause of the gateway heap growth under many REST long polls, and the outlier latency of the REST baseline with 1 s timeout.

## Found Bugs

None filed. The gateway OOMs show that our default load test gateway is undersized for many polling workers. Whether the heap growth under many REST long polls is also a gateway problem is open (see above).

## Next steps

Recommendations from this experiment:

- **Use job streaming.** It removes the polling load completely and has the best latency.
- **Avoid workers that poll without work,** for example one deployment or many replicas per rarely used job type. Using the same job type does not help, every worker polls on its own.
- **Reduce the polling rate where streaming is not possible:** keep or raise the long poll request timeout, and run fewer worker instances.
- **Size the gateway for the number of polling workers,** especially with REST. Count with about N / timeout gateway requests per second, multiplied by the partition count on the brokers.
- **Read broker activation metrics with the partition count in mind** before estimating the number of workers from them.

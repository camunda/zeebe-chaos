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

- **Idle workers add extra load to the cluster, exactly as the math says.** Every idle worker sends one `ActivateJobs` request per long poll timeout: N / 10 per second with the default 10 seconds long polling timeout, about N per second with 1 second timeout (a bit less in practice, see below).
- **The brokers multiply it by the partition count.** One gateway request becomes one `JOB_BATCH ACTIVATE` command *per partition*. With three partitions, 400 idle workers at 1 second caused about 1,030 broker commands per second.
- **Same or different job types made no difference at 50 idle workers.** The request rates match, so the gateway does not seem to aggregate idle requests per job type.
- **No throughput loss while the gateway stayed up, but it is not free.** With 400 idle workers at 1 second the brokers used 4.5 to 5.6 cores instead of about 2.3, and REST was the only protocol with a latency impact and dropped requests (about 2 per second, which is backpressure). Our cluster ran a realistic load with plenty of headroom. On a cluster that already runs near its limit, the extra commands compete with real work, so expect more backpressure and wasted capacity. We did not test that.
- **A small gateway can be overwhelmed by many idle workers or high request rates.** Our default load test gateway (0.45 CPU, 1 GiB) is sized for the normal load test, not for hundreds of pollers. It crash-looped with `OutOfMemoryError` on REST with 1000 idle workers (10 s) and 200 idle workers (1 s), which is about 100 to 200 requests per second. A 2 CPU, 2 GiB gateway (2 replicas) held 400 idle workers.
- **Job streaming removes most of the overhead:** almost no extra activations or records, broker CPU close to the baseline, and the best latency. 

## Chaos Experiment

Our hypothesis from the start was that:

- Idle workers put more load on the system and cause a throughput drop or throttling.
- The problem is worse with different job types. Workers on the same job type might do better, because the gateway might aggregate their requests.

### Setup

:::note
We used an 8.7 cluster, to match and reproduce a support case.
:::

All clusters ran Camunda 8.7.44 with the [load test setup](https://github.com/camunda/camunda/tree/main/load-tests/setup/stable-87) `stable-87`:

- 3 brokers (4 CPU, 4 GiB), 3 partitions, replication factor 3.
- A standalone gateway, 2 replicas with 450m CPU and 1 GiB each (our default). Later, we increased it to 2 CPU and 2 GiB per replica.
- *No secondary storage*, because we wanted to measure the primary storage only.
- The [`realistic` scenario](https://github.com/camunda/camunda/blob/main/load-tests/setup/scenarios/load-tester-values-realistic-benchmark.yaml): the starter creates 1 root process instance per second, and each root instance starts 50 child instances. The cluster therefore completes about 51 process instances per second (PI/s).


**Idle workers** are extra load tester deployments on job types that never get a job. Each has capacity 30 and INFO logging.

- **Different job types:** one deployment per idle worker, each with its own job type.
- **Same job type:** one deployment with N replicas.


Example configuration:

```yaml
# 200 workers on different job types: idle-001 ... idle-200
load-tester:
  workers:
    idle-001: {replicas: 1, capacity: 30, jobType: idle-job-type-001, logLevel: INFO}
```

**Protocols** were set on all workers, real and idle, with environment variables:

| Protocol | Environment variables |
| --- | --- |
| REST long poll | `CAMUNDA_CLIENT_PREFER_REST_OVER_GRPC=true`, `CAMUNDA_CLIENT_WORKER_DEFAULTS_STREAM_ENABLED=false` |
| gRPC long poll | `CAMUNDA_CLIENT_WORKER_DEFAULTS_STREAM_ENABLED=false` |
| gRPC streaming | none (the load tester default) |

Each combination of idle worker count, job type layout and protocol is one "arm" or "axis" of the experiment, run in its own namespace. 

We ran three sets of experiments:

1. **10 second long poll timeout** (Java client default): baselines for the three protocols, 10, 50 and 200 idle workers, same and different job types, plus 1000 idle workers on REST.
2. **1 second timeout** (`CAMUNDA_CLIENT_WORKER_DEFAULTS_REQUEST_TIMEOUT=PT1S`) to raise the request rate tenfold: baselines and 200 idle workers.
3. **Reproduction:** 400 idle workers on one job type, 1 second timeout, 2 CPU gateway, once per protocol. We wanted a polling rate like the production-like cluster described [below](#comparison-with-a-production-like-cluster).

The idle workers of the 1000 worker arm and the 400 worker arms had to use a smaller sizing (20m CPU, 256Mi requests) to fit the pods into the cluster. Idle workers do no work, so we do not expect that to change their request rate.

## Results

When looking at the results of 200 idle workers, we saw that these were causing around 20 more job activiations per second than the base test.

![200-polling](polling-load-200-worker-compared.png)

*Why is this happening:*

An idle long poll request stays open on the gateway until the long polling timeout, then returns empty. The worker sends the next one after its poll interval (100 ms by default). So each idle worker sends about one request per `long polling timeout + poll interval + round trip`:

At a 10 second timeout: about N workers / 10 per second. 200 idle workers add about 20 requests per second.

This fits our observation. Thinking about this when setting the long polling timeout to 1 second timeout it would cause request around N per second.
We observed that 400 idle workers produced about 340 requests per second, not 400, so one cycle took about 1.2 seconds.

*What this causes*

The gateway tries every partition before it parks a long poll request. One gateway request therefore becomes one `JOB_BATCH ACTIVATE` command per partition, and each command writes a command and an event record.

```mermaid
flowchart LR
    W["N idle workers"] -- "about N / timeout<br/>ActivateJobs per s" --> G["Gateway"]
    G -- "JOB_BATCH ACTIVATE" --> P1["Partition 1"]
    G -- "JOB_BATCH ACTIVATE" --> P2["Partition 2"]
    G -- "JOB_BATCH ACTIVATE" --> P3["Partition 3"]
```

Results from our experiments with different numbers of idle workers and long polling timeouts:

![Gateway requests and broker commands per second for different numbers of idle workers and timeouts](idle-workers-activations.png)

*Note:*

_In the baselines the brokers see about 4 commands per gateway request, not 3. We did not analyze this. Our unverified guess is that the long polls of the real workers are retried when new jobs arrive._

### Up to 200 idle workers: no visible effect

The following table shows 30 minute averages for different configurations of idle workers and long polling timeouts.


<!-- Based on 
https://camunda.slack.com/docs/T0PM0P1SA/F0CK8L6G3NV?focus_section_id=temp:C:FCIa1a92781299497845d21dce64
 -->

| Arm | Idle workers | Timeout| ActivateJobs/s | Broker CPU (cores) | Gateway CPU (cores) | PI/s |
| --- | --- | --- | --- | --- | --- |
| Baseline REST | 0 | 12.8 | 2.46 | 0.46 | 51.0 |
| REST, different types | 10 | 13.7 | 2.77 | 0.48 | 51.0 |
| REST, different types | 50 | 17.6 | 2.65 | 0.47 | 51.0 |
| REST, same type | 50 | 17.7 | 2.47 | 0.44 | 51.0 |
| REST, different types | 200 | 32.4 | 2.90 | 0.55 | 51.0 |
| Baseline gRPC long poll | 0 | 12.6 | 2.27 | 0.16 | 51.0 |
| gRPC long poll, different types | 200 | 32.3 | 2.56 | 0.17 | 51.0 |
| Baseline gRPC streaming | 0 | 0.8 | 2.40 | 0.13 | 51.0 |
| gRPC streaming, different types | 50 | 1.7 | 2.38 | 0.14 | 51.0 |
| gRPC streaming, same type | 50 | 1.8 | 2.59 | 0.17 | 51.0 |

- **The math holds:** about +1 request per second with 10 idle workers, +5 with 50, +20 with 200.
- **Same and different job types behave the same** at 50 idle workers with similar request rates and CPU. The gateway does not seem to aggregate idle requests per job type.


<!-- TODO ADD TO THE TABLE -->
<!-- - Job batch records  -->
<!-- - Job activation p99 -->
<!-- - process execution p99 -->

- **No throughput drop, no dropped requests, flat latency.** Job activation p99 stayed between 0.6 and 0.74 s and PI execution p99 at 3.7 to 3.9 s in all long poll arms. The 200 idle REST arm is slightly higher (job activation p99 0.74 s against 0.68 s).


- **REST costs the gateway more than gRPC:** CPU usage is higher on REST against on gRPC for the same request rate.
- **Streaming has no polling load** (1 to 2 activations per second even with 50 idle workers), and is faster: 

job activation p99 about 0.1 s against 0.6 to 0.7 s, PI execution p99 about 1.8 s against 3.7 s.

### Too many REST long polls crash a small gateway

In our load test we had a smaller gateway configured than we used in production like environments (like in our SaaS Env).

With the following configurations the small gateway could not handle the load:

- **1000 idle workers, 10 s, REST:** both gateway pods died with `java.lang.OutOfMemoryError: Java heap space` and went into CrashLoopBackOff.
- **200 idle workers, 1 s, REST:** the same OOM and CrashLoopBackOff. We deleted the arm, so it is not in the tables. The same arm on gRPC ran without a restart.

Both arms would send about 100 to 200 requests per second to a 450m CPU, 1 GiB gateway. We did not isolate whether the number of open long polls, the REST connections or the worker capacity of 30 drives the heap growth. We tried to reproduce the issue with a larger gateway configuration.

#### Reproduction with 400 idle workers

Based on our previous math: 400 idle workers at 1 second should produce about 400 gateway requests and about 1,200 broker commands per second.

Following table shows the last 15 minutes of each run. No arm had a gateway restart in this window. The 400 worker arms ran on the 2 CPU gateway, the two baselines on the small 450m CPU gateway.

<!-- TODO we should align the table formats -->

| Arm (1 s timeout) | Gateway requests/s | Broker commands/s | Broker CPU | Gateway CPU | Job activation p99 | Dropped/s |
| --- | --- | --- | --- | --- | --- | --- |
| Baseline REST | 13.2 | 52.8 | 2.23 | 0.43 | 12.9 s (outlier) | 0 |
| Baseline gRPC | 12.7 | 53.6 | 2.47 | 0.13 | 0.63 s | 0 |
| 400 idle REST (2 CPU gateway) | 338 | 1022 | 5.63 | 0.98 | 2.21 s | 2.04 |
| 400 idle gRPC long poll (2 CPU gateway) | 342 | 1039 | 4.51 | 0.39 | 0.70 s | 0.02 |
| 400 idle gRPC streaming (2 CPU gateway) | 7.1 | 21.7 | 2.61 | 0.16 | 0.05 s | 0 |

![Broker CPU, gateway CPU and job activation p99 with 400 idle workers per protocol](idle-workers-cost.png)

- **The prediction holds, minus the poll interval:** about 340 gateway requests and about 1,030 broker commands per second. The factor of 3 is the partition count.
- **Each extra command writes two records.** About 325 extra commands per partition and second caused about 650 to 700 extra records per second per partition, 28 to 30% more than the baseline of about 2,295. For REST and gRPC polling that is about 2,000 extra records per second over three partitions, for streaming only about 110.
- **CPU:** the brokers used 4.5 (gRPC) to 5.6 (REST) cores against about 2.3 at baseline. The gateways used about 1 core on REST, 0.4 on gRPC polling and 0.16 on streaming.
- **Latency and drops:** REST was the only arm with a visible effect, with about 2 dropped requests per second. gRPC polling stayed at the baseline latency.
- **Still no throughput loss:** all arms held 51 PI/s. Our cluster has plenty of headroom. On a cluster near its limit, or where one broker leads more than one partition, the extra records and CPU could matter. We did not test this.
- **The REST baseline with 1 s timeout is an outlier.** Its job activation p99 of 12.9 s and PI execution p99 of 21.9 s do not fit the normal throughput, drops and gateway. It has no idle workers, so idle polling is not the cause. We did not find the cause (a stale histogram from the start-up phase is possible).




## Conclusion

![comparison](compare-latencies.png)

The experiments show that idle workers can significantly increase the load on both the gateway and the brokers, even if they are not performing any actual work. The impact is more pronounced with shorter long poll timeouts and a higher number of partitions. Job streaming is an effective way to mitigate this overhead.

In detail:

- **Idle workers add extra load to the cluster, exactly as the math says.** Every idle worker sends one `ActivateJobs` request per long poll timeout. Formula: N worker / long polling timeout gives us how many requests are sent.
- **The brokers load multiplies by the partition count.** One gateway request becomes one `JOB_BATCH ACTIVATE` command *per partition*. With three partitions, we saw that 400 idle workers at 1 second caused about 1,030 broker commands per second extra.
- **Same or different job types made no difference at 50 idle workers.** The request rates match, so the gateway does not seem to aggregate idle requests per job type.
- **No throughput loss while the gateway stayed up, but it is not free.** With 400 idle workers at 1 second the brokers used 4.5 to 5.6 cores instead of about 2.3, and REST was the only protocol with a latency impact and small amount of dropped requests. But, our cluster ran a realistic load with plenty of headroom. On a cluster that already runs near its limit, the extra commands compete with real work, so expect more backpressure and wasted capacity. We did not test that.
- **A small gateway can be overwhelmed by many idle workers or high request rates.** Our default load test gateway (0.45 CPU, 1 GiB) is sized for the normal load test, not for hundreds of pollers. It crash-looped with `OutOfMemoryError` on REST with 1000 idle workers (10 s long polling timeout) and 200 idle workers (1 s long polling timeout), which is about 100 to 200 requests per second. A 2 CPU, 2 GiB gateway (2 replicas) held 400 idle workers.
- **Job streaming removes most of the overhead:** almost no extra activations or records, broker CPU close to the baseline, and the best latency. 


## Next steps

- **Use job streaming.** It removes the polling load and has the best latency. - We documented this as recommendation in our [sizing documentation](https://docs.camunda.io/docs/apis-tools/choose-between-rest-and-grpc/#streaming-or-polling).
- **Avoid workers that poll without work,** for example one deployment or many replicas per rarely used job type. Using the same job type does not help, every worker polls on its own.
- **Reduce the polling rate where streaming is not possible:** keep or raise the long poll request timeout, and run fewer worker instances.
- **Size the gateway for the number of polling workers,** especially with REST. Expect about N / timeout gateway requests per second, multiplied by the partition count on the brokers.
- **Read broker activation metrics with the partition count in mind** before estimating the number of workers from them.

### Not covered

What we have not covered and what might be potential for next investigations include:

- A long running soak, to see heap and backlog over hours.
- A mix of REST and gRPC workers on the same gateway.
- 1000 idle workers on a 2 CPU, 2 GiB gateway.
- A cross check on 8.10.
- A cluster that runs near its limit.
- An ingress or proxy between the workers and the gateway.
- The cause of the gateway heap growth under many REST long polls.

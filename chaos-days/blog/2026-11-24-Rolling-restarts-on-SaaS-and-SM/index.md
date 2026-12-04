---
layout: posts
title:  "Rolling restarts on SaaS and Self-Managed"
date:   2026-11-24
categories:
  - chaos_experiment
  - availability
tags:
  - availability
  - performance
authors:
  - zell
  - jon
---

# Chaos Day Summary

Job workers can run into connectivity, throughput and backpressure problems when the cluster restarts or updates. Over three days (2026-11-23 to 2026-11-25) we restarted gateways, brokers and Elasticsearch of SaaS clusters (8.7 and 8.10) under a realistic load, and repeated the broker restarts on six Self-Managed (SM) clusters (8.7 and 8.10, three client protocols each). We also tested whether the StatefulSet setting `spec.minReadySeconds` softens a rolling restart of the brokers.

<!--truncate-->

**TL;DR;**

- **Gateway restarts in SaaS had no or only a marginal impact**, on 8.7 and 8.10, rolling or forced. SaaS runs the gateways as a separate Deployment, and Kubernetes starts a new gateway pod before it stops an old one.
- **Broker rolling restarts hurt.** On SaaS 8.7 throughput and requests dropped by about 70 to 80%, with backpressure spikes of 80 to 90%. On SaaS 8.10 the job activations dropped from about 140 to about 60 per second.
- **`minReadySeconds=90` softened the broker restart on SaaS.** On 8.7 one run showed almost no impact, the second about 10 to 20%. On 8.10 with REST streaming the activations of the most affected worker dropped by about 5% instead of about 30%. The rollout takes longer.
- **Job streaming is less affected than long polling**, on SaaS and on SM. Enabling streaming on SaaS 8.10 also raised the throughput by 12 to 18%.
- **Elasticsearch rolling restarts had no measurable impact** on 8.7 and 8.10 under constant load, without overload or backlog.
- **SM 8.7 (standalone gateway) behaves like SaaS. SM 8.10 (embedded gateway) is worse**, and REST long polling stopped completing jobs for about 6 minutes. `minReadySeconds` did not help there. We found the cause two days later, see [Missing client connect timeout](https://camunda.github.io/zeebe-chaos/2026/11/26/Missing-client-connect-timeout).
- **The clients log errors that the client metrics do not show.**

All results are single runs. Day one and two ran on different clusters and versions, and the SM clusters shared one benchmark cluster, so differences between runs are indicative.

## Questions and plan

We wanted to answer:

- How do job workers behave when the gateways, the brokers or Elasticsearch restart, gracefully (rolling) and forcefully?
- Does `spec.minReadySeconds` on the broker StatefulSet reduce the impact of a rolling restart?
- Does the client protocol (REST or gRPC) and the activation mode (long polling or streaming) change the impact?
- Is the behavior the same on SaaS and SM, and on 8.7 and 8.10?

The plan: set up a SaaS cluster, run a load test with a realistic workload for a longer time, observe the load from the cluster and the client side, restart gateways and brokers, and watch how the applications and the load behave. Restarting the ingress layer and checking its idle timeout for long running connections were also on the list. We did not get to them.

## Setup

### SaaS clusters

| Cluster | Version | Size | Days | Client |
| --- | --- | --- | --- | --- |
| A | 8.10.10 | G3-M, GCP `northamerica-northeast1` | 2026-11-23 (load since 2026-11-20), 2026-11-24 (Elasticsearch), 2026-11-25 | 8.8+ load tester |
| B | 8.7 (8.7.39 according to our setup notes) | G3-M | 2026-11-24 | 8.7 load tester, built from `stable/8.7` |

We could not create an 8.7 cluster on day one (no generation was available), so day one ran on 8.10.

The load tester runs the `realistic` scenario (bank dispute handling, six job types): the starter creates about 1 process instance per second, and six worker deployments with one replica each handle the jobs. The process shape still produces a lot of jobs:

| Job type | Activations/s, cluster A | Activations/s, cluster B |
| --- | --- | --- |
| `get-vendor-info` | about 50 | about 55 |
| `proof-from-vendor` | about 50 | about 55 |
| `refunding` | about 44 | about 41 |
| `customer-notification`, `extract-data`, `inform-about-successful-claim` | about 1 each | about 1 each |

Protocols on SaaS:

- **Cluster A, days one and two:** the workers use REST with long polling. The starter uses gRPC. This was not on purpose, it is the chart default (`CAMUNDA_CLIENT_PREFER_REST_OVER_GRPC=false`), and only the six worker deployments were switched. So instance creation goes over gRPC, job activation, completion and message publication over REST.
- **Cluster B:** REST for the starter and the workers, long polling (the log shows `preferRestOverGrpc=true` and `streamEnabled=false`). The 8.7 load tester reads these settings under `camunda.client.zeebe.*`, the variables for the 8.8+ names have no effect there.
- **Cluster A, day three:** the workers were switched to REST streaming, gRPC streaming and back to REST long polling. The starter was not changed.

The 8.7 load tester has fewer metrics: job activations and invocations per worker and starter metrics, but no data availability check, no HTTP client metrics and no worker outcome metrics. We first tried the 8.8+ load tester against cluster B, but the 8.7 SaaS cluster returned 404 for `POST /v2/process-instances/search`, which broke its availability check. After the start of the 8.7 load tester all pods ran without restarts, the starter created 1.0 process instances per second, the response latency p99 was about 0.7 seconds, and all job types were activated and handled at the same rate.

### How we triggered the restarts

- **Pause the reconciliation.** The SaaS operator reconciles the cluster and undoes a manual change. A `kubectl rollout restart deployment` on the gateways without the pause created no new pods. We paused the reconciliation of the cluster for all restarts and resumed it afterwards.
- **Rolling restarts:** `kubectl rollout restart deployment` for the gateways, `kubectl rollout restart statefulset zeebe` for the brokers, `kubectl rollout restart statefulset elasticsearch-es-master` for Elasticsearch.
- **Forced deletes of gateway pods:** `kubectl delete pod --grace-period=1`, `kubectl delete pod --now`, and deleting both gateway pods at once by label.
- **`minReadySeconds`:** we set `spec.minReadySeconds: 90` on the broker StatefulSet with `kubectl edit` on SaaS and `kubectl patch` on SM. The field is not part of the pod template, so setting it does not restart the pods. The next `rollout restart` uses it. With it, the StatefulSet waits until a new pod has been ready for 90 seconds before it replaces the next pod. See the [Kubernetes documentation](https://kubernetes.io/docs/concepts/workloads/controllers/statefulset/#minimum-ready-seconds) and the [announcement blog post](https://kubernetes.io/blog/2021/08/27/minreadyseconds-statefulsets/).

### SaaS versus SM

- **SaaS** runs the gateways as a separate Deployment and the brokers as a StatefulSet. A rolling restart of the Deployment first [creates a new pod and then deletes an old one](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#creating-a-deployment), so there is always a ready gateway. Clients connect through the SaaS ingress.
- **SM 8.7** ships the same split: a separate gateway Deployment (two replicas in our tests) and a broker StatefulSet.
- **SM 8.8 and later** run one StatefulSet with an embedded gateway. A broker restart is also a gateway restart, and the client connections to that pod go down.
- In our SM tests the clients connect directly to the Kubernetes Service inside the namespace (`http://camunda:8080` on 8.10), with no ingress in between.

Times on SaaS are CET (UTC+1), the times of the SM experiments are UTC.

## Chaos Experiment: SaaS 8.10, gateway and broker restarts (2026-11-23)

### Expected

Restarting a gateway, rolling or forced, causes at most a short dip, since the clients retry on the other gateway. A rolling restart of the brokers causes a short dip while the partition leaders move.

### Actual

#### Weekend baseline

The load ran on cluster A from Friday 2026-11-20 and was mostly stable over the weekend. Still, the cluster accumulated several thousand process instances. The starter saw 0 to 1 instances in flight, so these are not visible from the client side. We did not verify where they come from. One candidate: a missing `CREATE` permission on `MESSAGE` had caused 403 responses on `POST /v2/messages/publication` earlier, so instances may wait for the message `dispute_process_receive_documents`. Since the fix there were no 403 responses anymore.

On 2026-11-22 at about 22:00 CET throughput dropped and backpressure rose, for about 6.5 hours until about 04:30 CET. The workers show it as well:

| Job type | Before (jobs/s) | During the dip (jobs/s) |
| --- | --- | --- |
| `refunding` | about 44 | about 35 |
| `get-vendor-info` | about 50 | about 45 to 47 |
| `inform-about-successful-claim` | 0.88 | 0.70 |

The response time in the load tester went up to 1 second. The starter data availability p99 (time until an instance is visible in secondary storage) is mostly 5 to 9 seconds, with peaks of 23 to 28 seconds. We do not know why the dip happened. We think the cluster was not at its limit.

The worker pods were replaced without us restarting them: `get-vendor-info` had about 12 different pod names since 2026-11-20, `refunding` 6, `proof-from-vendor` 4. Only `customer-notification`, the starter and partly `inform-about-successful-claim` kept their pods. A preemption or eviction on the shared benchmark cluster is possible, we did not check it.

#### Gateway restarts

| Time (CET) | Action | Observation |
| --- | --- | --- |
| 13:50 | `rollout restart` of the gateway Deployment, reconciliation active | no new pods, we assume the reconciliation stopped it |
| 13:51 | deleted both gateway pods at once (graceful) | marginal impact |
| about 14:03 | reconciliation paused, rolling restart | a new pod was started first, then an old one terminated, there was always a ready gateway |
| 14:12 | deleted one gateway pod with `--grace-period=1` | the gateway stopped immediately and a new one started |
| 15:17 | `rollout restart` of the gateway Deployment | small dip, the duration of the availability check went up, slightly more backpressure, the same client warnings as before |
| 15:29 | deleted one gateway pod with `--now` | the container stopped at 15:29:59 and the new one started at 15:30:03, the recovery took a bit longer, little impact on the clients |
| 15:39 | deleted both gateway pods with `--now` | our notes only conclude that the gateway restarts had less impact than the broker restart below |

Between 14:12 and 15:17 the results were hard to read. Elasticsearch was slow, the exporter built up a backlog, and the brokers passed this as backpressure to the clients. One idea was that a restarted gateway creates the schema again and causes this overhead. The logs indicate that this step is a no-op or skipped, so we could not confirm it. We also saw `DEBUG` client logs for a `503` response in this window and did not find out whether that is expected.

The clients with long polling show the backpressure of the cluster prominently in their logs. They log warnings, for example about backpressure, regularly, even without restarts. We think this is more visible with long polling than with job streaming.

#### Broker rolling restart

At 15:50 CET we ran `kubectl rollout restart statefulset zeebe`. The leadership moved between the brokers, processing and request handling went down, and the job activation and handling of the workers dropped from about 140 to about 60 per second. The clients logged many more warnings than for the gateway restarts, mostly deadline exceeded. We think this happens because a broker without a leader for a partition sends no response. How much the clients were affected in the end is not clear from the client metrics.

## Chaos Experiment: SaaS 8.7, restarts and `minReadySeconds` (2026-11-24)

### Expected

The same as on 8.10, with the 8.7 client against the 8.7 cluster. With `minReadySeconds=90` the cluster has time to settle the leadership before the next broker goes down, and the dip should get smaller.

### Actual

#### Before the restarts

The 8.10 cluster A showed up in maintenance mode in the console that morning, and its client metrics showed a drop of requests. The drop came from a worker restart. Cluster B also showed as healthy first, and in maintenance mode after we paused its reconciliation. We assume the console shows a paused reconciliation as maintenance mode, we did not verify this.

At the start, cluster B did not complete 100% of the process instances and jobs. The completion of process instances lagged behind, and the SLI dashboard counted the backpressure on job activations and message publications as errors. Over the day we also saw backpressure spikes every 2 to 5 minutes. The broker logs show snapshots constantly, so snapshots are a candidate, which we did not verify.

#### Gateway rolling restart

At 11:53 CET we ran `kubectl rollout restart deployment zeebe-gateway`. A new gateway pod started next to the two old ones. We saw no measurable impact.

#### Broker rolling restarts

| Run | Restart (CET) | `minReadySeconds` | Result |
| --- | --- | --- | --- |
| 1 | about 12:10 | not set | rollout from `zeebe-2` over `zeebe-1` to `zeebe-0`, done at 12:13. Processing and requests dropped by about 70 to 80%, backpressure spiked to 80 to 90%, the SLO was missed. Backpressure stayed higher after the restart. |
| 2 | 12:31 to 12:32 | not set | similar effect on the clients, the disruption was a bit longer |
| 3 | 13:02 | 90 | only smaller dips in throughput, no drop in the client metrics, no significant backpressure |
| 4 | 13:24 | 90 | an impact of about 10 to 20% on processing and requests, and a slight increase in backpressure, also in the client metrics |

The rollouts with `minReadySeconds` clearly took longer than the ones without. The percentages of run 1 and 4 come from our summary of the day, which we read from the dashboards. The detailed notes only show screenshots for these runs, so we cannot check them in more detail here.

In runs 1 and 2 the leadership changed a lot. Looking at the leader changes and the throughput, the impact only started when the second broker went unready. This is why we tried `minReadySeconds`: give the cluster time to move the leaders back before the next broker goes down.

The client logs of run 2 show many of these:

- `Failed to write client request to partition '2', because the request limit is exhausted.`
- `Failed to activate jobs due to Failed with code 429: 'Too Many Requests'`

With `minReadySeconds` (run 3) the clients still logged errors that look serious:

- `ProblemException: Failed with code 500: 'Internal Server Error'` with `Unexpected error occurred during the request processing: No remote message handler registered for this message, subject command-api-1`
- `ProblemException: Failed with code 503: 'Service Unavailable'` with `Expected to handle REST API request, but there was a connection error with one of the brokers`

The SLI dashboard showed these errors as well. Its panels are mostly binary (there is an error or not), the error rate itself was much lower than in the runs without the setting.

#### Elasticsearch rolling restarts

| Cluster | Restart (CET) | Result |
| --- | --- | --- |
| B, 8.7 | about 18:17 | no impact on the SLI dashboard, backpressure up by 1 to 2%, no measurable impact on the clients |
| A, 8.10 | about 20:15 | no impact on the SLI dashboard, a spike in exporting after the first pod restart and some backpressure, no measurable impact on the clients |

On both versions the Elasticsearch rollout took much longer than the Zeebe rollouts. We think the impact mostly depends on how long Elasticsearch is unavailable. This holds for a constant load without overload and without an existing backlog. With a backlog, and with flow control as in SaaS, the picture may change.

## Chaos Experiment: SaaS 8.10, protocols with and without `minReadySeconds` (2026-11-25)

Streaming had looked less affected by restarts in earlier SM experiments, so we repeated the broker rolling restart on cluster A (8.10) with three worker setups, each without and with `minReadySeconds=90`. The SaaS rollout of `minReadySeconds` had not happened yet. We did not repeat this on 8.7, since the SaaS deployment is the same for both versions and we saw no version difference on the earlier days.

### Expected

Streaming is less affected than long polling, and `minReadySeconds` reduces the dip in each setup.

### Actual

| Setup | Restart (CET) | `minReadySeconds` | Result |
| --- | --- | --- | --- |
| REST streaming | 10:42 | not set | dip in throughput. `refunding` activations dropped from 82 to 56 per second (about 30%). Peak error rate about 12%. |
| REST streaming | 11:48 | 90 | `refunding` activations dropped from 78 to 74 per second (about 5%), peak error rate about 5% |
| gRPC streaming | 13:19 | 90 | only a slight dip, more job handler executions in the client metrics (maybe retries). An unplanned broker restart followed the rollout, also with little impact. |
| gRPC streaming | 13:55 | not set | a bigger drop in requests and throughput than with the setting, the client metrics still show a marginal impact compared to REST long polling |
| REST long polling | 16:18 | not set | lower traffic than with streaming, the biggest drop of all runs, and instability after the restart |
| REST long polling | after 16:43 | 90 (not verified, see below) | the setting mitigated the drop of throughput and requests |

- **Enabling REST streaming raised the throughput by 12 to 18%** at about 09:57 CET. The cluster started to complete the process instances it had accumulated. Switching from REST to gRPC streaming showed little further difference, and switching back to REST long polling dropped the performance right away.
- **`refunding` is the most affected worker.** Not all workers were affected equally.
- **The peak error rate with the setting is unclear.** Our notes say "12% vs ~5s". We read it as about 5%, the dashboard is not available anymore to check it.
- **The long polling run with the setting is the weakest data point.** The notes record that the StatefulSet was edited at 16:43, but the check afterwards ran against the namespace of the 8.7 cluster B, which had `minReadySeconds: 90` since the day before. They also record no restart command for this run, only the dashboard result. We believe the edit set the value on cluster A, but the notes do not prove it.
- **The gRPC run without the setting has one contradicting sentence.** One note says "without `minReady` it is reduced", the next note, the dashboard and our summary say the impact was higher without the setting. We go with the latter.

## Chaos Experiment: six SM clusters (2026-11-25)

We compared how the clients behave during a broker rolling restart for REST long polling, REST streaming and gRPC streaming, on 8.7 and on 8.10, with the same `realistic` scenario.

### Setup

| Cluster | Version | Protocol | Worker mode |
| --- | --- | --- | --- |
| 8.7 REST long poll | 8.7 | REST | long polling |
| 8.7 REST streaming | 8.7 | REST | streaming |
| 8.7 gRPC streaming | 8.7 | gRPC | streaming |
| 8.10 REST long poll | 8.10 | REST | long polling |
| 8.10 REST streaming | 8.10 | REST | streaming |
| 8.10 gRPC streaming | 8.10 | gRPC | streaming |

- Scenario `realistic` with 1 process instance per second, Elasticsearch as secondary storage, Optimize and read benchmarks off, lifetime of one day. The rest are the defaults of our load test setup in camunda/camunda.
- All clusters of one version run the same load tester image. The images were built from the stable branches.
- **8.10:** broker StatefulSet `camunda`, 3 replicas, embedded gateway, image built from `stable/8.10`, which already has the worker metrics.
- **8.7:** broker StatefulSet `zeebe`, 3 replicas, plus 2 standalone gateways, `camunda/zeebe:8.7.46`. The 8.7 load tester has no worker metrics, so we ported them by hand. The 8.7 worker uses the `ZeebeClient` API.
- **Long polling:** `CAMUNDA_CLIENT_WORKER_DEFAULTS_STREAM_ENABLED=false` (8.10) or `CAMUNDA_CLIENT_ZEEBE_DEFAULTS_STREAM_ENABLED=false` (8.7). Streaming is the load tester default.
- **REST:** `global.preferRest.enabled=true`, on 8.7 also `CAMUNDA_CLIENT_ZEEBE_PREFER_REST_OVER_GRPC=true`, because the 8.7 `application.yaml` hard codes gRPC. gRPC: `global.preferRest.enabled=false`.
- `minReadySeconds` was not set in any cluster in round 1.

### Procedure per cluster

1. Wait until all pods are ready and jobs complete.
2. Warm up for 10 minutes.
3. `kubectl rollout restart statefulset` on the brokers.
4. Observe 10 minutes of recovery.

Round 1 restarted all six clusters at 12:21:13 UTC without `minReadySeconds`. Round 2 set `minReadySeconds=90` with `kubectl patch` and restarted all six at 12:57:28 UTC.

We compare the job completions per second on the broker side (`zeebe_job_events_total{action="completed"}`, 1 minute rate at full minutes), backpressure, and timed out jobs. On 8.10 and the 8.7 hand port we also read the worker metrics: `worker_job_completions_total` by outcome, `worker_message_publications_total`, `worker_job_completion_tracking_dropped_total` and `worker_job_completions_pending`.

### Preconditions

We checked all six clusters at about 12:15 UTC, after at least 10 minutes of steady state.

Protocol, from the broker metrics (`http_server_requests_seconds_count` for REST, `grpc_server_requests_received_messages_total` for gRPC):

| Cluster | REST requests/s | gRPC messages/s | Result |
| --- | --- | --- | --- |
| 8.10 REST long poll | 233 | 1 | REST |
| 8.10 REST streaming | 221 | 1 | REST |
| 8.10 gRPC streaming | 16 | 206 | gRPC |
| 8.7 REST long poll | 228 | 2 | REST |
| 8.7 REST streaming | 156 | 2 | REST |
| 8.7 gRPC streaming | 11 | 208 | gRPC |

Streaming, from `zeebe_broker_open_job_stream_count` and `zeebe_broker_jobs_pushed_count_total`:

| Cluster | Open job streams | Jobs pushed/s | Result |
| --- | --- | --- | --- |
| 8.10 REST long poll | 141 | 0 | polling only |
| 8.10 REST streaming | 159 | 152 | streaming |
| 8.10 gRPC streaming | 159 | 155 | streaming |
| 8.7 REST long poll | 84 | 0 | polling only |
| 8.7 REST streaming | 102 | 97 | streaming |
| 8.7 gRPC streaming | 102 | 150 | streaming |

The open streams in the long polling clusters come from the starter and the workers of the other job types. The pushed rate of 0 shows that no job is pushed there. With REST streaming the jobs are pushed over a gRPC stream, all other calls stay on REST.

Steady state:

- Five clusters completed about 153 jobs per second with 2 to 60 active process instances.
- **8.7 REST streaming was not in steady state.** It completed only about 96 jobs per second. `dispute_process_request_proof_from_vendor` was pushed at 49.8 per second but completed at 43.8 per second, and the active process instances grew (1011, 1585, 2067, 2586 at 10 minute steps, about 26k open send task jobs). All completions were successful, with no timeouts, and 21 pending completions. The REST streaming workers on 8.7 could not keep up with the load. The image and configuration are the same as in the other 8.7 clusters, only the transport and streaming flags differ, so this is a baseline finding, not a setup error.
- The first 8.7 deployment used a wrong image tag. Starter and workers were in `ImagePullBackOff` for about 16 minutes, so every 8.7 cluster built up a small backlog before the warm up.

### Results per cluster

All tables show the job completions per second on the broker side. Timed out jobs are counted over 12 minutes in round 1 and over 30 minutes in round 2, so the round 2 counts cover a longer window.

#### 8.7 REST long polling

Round 1, window 12:11 to 12:33 UTC:

| Time (UTC) | 12:11 to 12:21 (before) | 12:22 | 12:23 | 12:24 | 12:25 on |
| --- | --- | --- | --- | --- | --- |
| Completed jobs/s | about 153 | 133 | 0 | 169 (catch-up) | 153 |

- The rollout replaced `zeebe-2`, `zeebe-1` and `zeebe-0` within about 2 minutes. Completions were back at the baseline after 3 minutes.
- About 131 jobs timed out. The worker metrics recorded no failure outcome, pending completions peaked at 29, nothing was dropped.
- At about 12:31 the node taint manager evicted a gateway pod (`TaintManagerEviction`), and completions dropped to 6 (12:32) and 2 (12:33) jobs per second. This is not part of the experiment. The broker restart alone caused 3 minutes of impact.

Round 2 with `minReadySeconds=90`, window 12:47 to 13:11 UTC, pods restarted at 12:57:26 (`zeebe-2`), 12:59:37 (`zeebe-1`) and 13:01:43 (`zeebe-0`):

| Time (UTC) | 12:47 to 12:57 (before) | 12:58 | 12:59 | 13:00 | 13:01 | 13:02 | 13:03 to 13:11 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Completed jobs/s | about 150 to 165 | 57 | 153 | 50 | 154 | 58 | 153 to 154 |

- One dip of about 1 minute per pod restart, down to 57, 50 and 58 jobs per second (about 35% of the baseline), at the baseline in between.
- About 85 jobs timed out (round 1: 131).

#### 8.7 REST streaming

Round 1:

| Time (UTC) | 12:11 to 12:21 (before) | 12:22 | 12:23 | 12:24 | 12:25 on |
| --- | --- | --- | --- | --- | --- |
| Completed jobs/s | about 97 | 63 | 22 | 91 | 85 to 100 |

- Lowest minute 22 jobs per second (23% of the degraded baseline), back at the baseline after 3 minutes.
- About 92 jobs timed out, no failure outcome, pending completions peaked at 24, nothing dropped.
- The backlog of about 2.6k active process instances kept growing before and after the restart.

Round 2, pods restarted at 12:57:26, 12:59:30 and 13:01:34:

| Time (UTC) | 12:47 to 12:57 (before) | 12:58 | 12:59 | 13:00 | 13:01 | 13:02 | 13:03 to 13:11 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Completed jobs/s | 85 to 108 (about 95) | 32 | 93 | 33 | 92 | 30 | 82 to 101 |

- One dip per pod restart, down to 32, 33 and 30 jobs per second (about a third of the baseline).
- About 32 jobs timed out (round 1: 92). The degraded baseline did not change.

#### 8.7 gRPC streaming

Round 1:

| Time (UTC) | 12:11 to 12:21 (before) | 12:22 | 12:23 | 12:24 on |
| --- | --- | --- | --- | --- |
| Completed jobs/s | 153 | 110 | 112 | 153 to 160 |

- Lowest minute 110 jobs per second (72% of the baseline), back at the baseline after 2 minutes. The smallest impact of the six clusters.
- About 355 jobs timed out, no failure outcome, pending completions peaked at 15, nothing dropped.

Round 2, pods restarted at 12:57:27, 12:59:29 and 13:01:32:

| Time (UTC) | 12:47 to 12:57 (before) | 12:58 | 12:59 | 13:00 | 13:01 | 13:02 | 13:03 to 13:11 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Completed jobs/s | about 153 | 61 | 153 | 58 | 153 | 45 | 153 to 165 |

- One dip of about 1 minute per pod restart, down to 61, 58 and 45 jobs per second (lowest 29% of the baseline).
- Each dip is short, but the lowest minute is deeper than in round 1, and there are three of them.
- About 269 jobs timed out (round 1: 355).

#### 8.10 REST long polling

Round 1:

| Time (UTC) | 12:11 to 12:21 (before) | 12:22 | 12:23 to 12:28 | 12:29 | 12:30 | 12:31 on |
| --- | --- | --- | --- | --- | --- | --- |
| Completed jobs/s | about 154 | 4 | 0 | 45 | 228 (catch-up) | 209 to 221 |
| Jobs activated by the workers/s | 152 | 19 | 0 | 188 | 223 | 215 to 225 |

- **6 minutes without any completion** (12:23 to 12:28), and 4 jobs per second in the minute before. Our notes call it "about 7 minutes", which counts 12:22 as well. The workers activated nothing in these minutes, on the client side (`camunda_client_worker_job_activated_total`) and on the broker side. The completions did not fail, there was nothing to complete.
- The load was caught up afterwards (228 jobs per second).
- Worker failures: job completion `http_404` about 7 and `ClientException` about 7, message publication `http_503` about 4. About 24 jobs timed out, pending completions peaked at 29, nothing dropped.

Round 2, pods restarted at 12:57:29 (`camunda-2`), about 13:00:45 (`camunda-1`) and 13:03:15 (`camunda-0`):

| Time (UTC) | before | 12:58 | 12:59 | 13:00 | 13:01 | 13:02 | 13:03 | 13:04 | 13:05 | 13:06 | 13:07 | 13:08 | 13:09 | 13:10 | 13:11 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Completed jobs/s | 153 | 26 | 2 | 5 | 9 | 0 | 21 | 36 | 0 | 61 | 232 | 214 | 2 | 0 | 62 |

- **No improvement.** 0 to 36 jobs per second for 7 minutes (12:59 to 13:05), then catch-up with 232 and 214 jobs per second.
- **The values from 13:09 are not part of the comparison.** The node taint manager evicted `camunda-1` at about 13:08:04, the pod could not be scheduled for about 1.5 minutes (`FailedScaleUp`, GCE out of resources) and ran again at 13:09:45.
- Failures over 30 minutes, including the eviction: completion `http_404` about 113, `ClientException` about 50. About 347 jobs timed out (round 1: 24). Nothing dropped.

#### 8.10 REST streaming

Round 1:

| Time (UTC) | 12:11 to 12:21 (before) | 12:22 | 12:23 | 12:24 | 12:25 | 12:26 | 12:27 | 12:28 | 12:29 | 12:30 | 12:31 to 12:33 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Completed jobs/s | about 152 | 123 | 116 | 33 | 11 | 90 | 164 | 139 | 182 | 264 (catch-up) | 194, 163, 155 |

- Lowest minute 11 jobs per second (7% of the baseline). The impact lasted about 4 minutes (12:22 to 12:26), the catch-up until about 12:32.
- Worker failures: job completion `http_404` about 243 and `ClientException` about 155, message publication `TimeoutException` about 168.
- **The completion tracking overflowed.** Pending completions reached the queue capacity of 10000, and about 16.4k completion trackings were dropped. About 12.3k jobs timed out and about 1.1k failed. This is the most lost work of the six clusters, although the completion rate recovered within 4 minutes. A likely cause, not verified: the brokers kept pushing jobs while the completions over REST failed or hung, so the pending queue filled up.

Round 2, pods restarted at 12:57:58, 13:00:47 and 13:03:21:

| Time (UTC) | before | 12:58 | 12:59 | 13:00 | 13:01 | 13:02 | 13:03 | 13:04 | 13:05 | 13:06 | 13:07 | 13:08 | 13:09 | 13:10 | 13:11 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Completed jobs/s | 153 | 51 | 156 | 157 | 57 | 134 | 42 | 145 | 52 | 72 | 251 | 247 | 190 | 186 | 153 |

- **Dips on the broker side, no outage.** Completions never reach 0. The lowest minute is 42 jobs per second (27% of the baseline), with further dips to 51, 57, 52 and 72, catch-up at 13:07 and 13:08, baseline from 13:11.
- **The client side looks worse and does not line up minute by minute.** The successful completions of the workers are 0 to 2 per second at 12:59, 13:00, 13:02, 13:03 and 13:05, with 360 at 13:01 and 253 and 423 at 13:06 and 13:07. We did not find out why the two sides disagree.
- Failures over 30 minutes: completion `http_404` about 810, `ClientException` about 17. About 3.1k completion trackings dropped (round 1: 16.4k). About 21k jobs timed out (round 1: 12.3k), so far more jobs time out than in round 1, although the brokers keep completing.

#### 8.10 gRPC streaming

Round 1:

| Time (UTC) | 12:11 to 12:21 (before) | 12:22 | 12:23 | 12:24 | 12:25 | 12:26 on |
| --- | --- | --- | --- | --- | --- | --- |
| Completed jobs/s | about 152 | 117 | 68 | 43 | 182 (catch-up) | 141 to 164 |

- Lowest minute 43 jobs per second (28% of the baseline), back at the baseline after about 3 minutes.
- Worker failures: job completion `grpc_not_found` about 64, message publication `grpc_resource_exhausted` about 122 (backpressure). About 781 jobs timed out and about 93 failed. Pending completions peaked at 41, nothing dropped.

Round 2, pods restarted at 12:57:59, 13:00:49 and 13:03:22:

| Time (UTC) | 12:47 to 12:57 (before) | 12:58 | 12:59 | 13:00 | 13:01 | 13:02 | 13:03 | 13:04 to 13:11 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Completed jobs/s | about 153 | 65 | 164 | 155 | 53 | 147 | 155 | 137 to 158 |

- Short separate dips at 12:58 and 13:01, lowest 53 jobs per second (35% of the baseline). Our notes list a third dip of 76 jobs per second from a sample at 13:03:30. The full minute value at 13:03 is 155, so this dip is shorter than a minute.
- Not a clear gain in depth (53 against 43), but the dips are shorter and separate.
- Failures over 30 minutes: completion `grpc_not_found` about 48, nothing else. About 174 jobs timed out (round 1: 781).

### Summary of both rounds

| Cluster | Round 1 lowest (baseline) | Round 1 impact | Round 2 lowest | Round 2 pattern | Timed out, round 1 (12 min) | Timed out, round 2 (30 min) |
| --- | --- | --- | --- | --- | --- | --- |
| 8.7 gRPC streaming | 110 (153) | 2 min | 45 | three 1 min dips (61, 58, 45) | 355 | 269 |
| 8.7 REST long poll | 0 for 1 min (153) | 3 min | 50 | three 1 min dips (57, 50, 58) | 131 | 85 |
| 8.7 REST streaming | 22 (97) | 3 min | 30 (about 95) | three 1 min dips (32, 33, 30) | 92 | 32 |
| 8.10 gRPC streaming | 43 (152) | 3 min | 53 | short dips (65, 53, 76 at 13:03:30) | 781 | 174 |
| 8.10 REST streaming | 11 (152) | 4 min, catch-up 10 min | 42 | dips 12:58 to 13:06, catch-up to 13:10 | 12.3k | 21k |
| 8.10 REST long poll | 0 for 6 min (154) | 7 min | 0 to 36 for 7 min | catch-up at 13:07, `camunda-1` evicted 13:08 | 24 | 347 |

What the data shows:

- **`minReadySeconds=90` spaces the pod restarts.** On 8.7 and on 8.10 gRPC the single dip of 2 to 3 minutes became one dip of about 1 minute per pod.
- **The lowest minute improved on four of six clusters** (8.7 REST long poll 0 to 50, 8.7 REST streaming 22 to 30, 8.10 gRPC 43 to 53, 8.10 REST streaming 11 to 42), got worse on 8.7 gRPC streaming (110 to 45) and stayed at or near 0 on 8.10 REST long polling. Our summary of the day says the depth is "similar, lowest 30 to 40% of the baseline". That holds for the per pod dips on 8.7 and 8.10 gRPC, not for the comparison with round 1.
- **Timed out jobs went down on four of six clusters** and up on 8.10 REST streaming (12.3k to 21k) and 8.10 REST long polling (24 to 347, including the eviction). The round 2 window is longer, so the decreases are, if anything, larger than shown.
- **The rollout takes longer.** In round 1 the 8.7 rollout replaced all three brokers within about 2 minutes. In round 2 the first and the last pod restart were about 4 minutes apart on 8.7 and about 5.5 minutes apart on 8.10.
- **gRPC streaming had the smallest impact on both versions.**
- **8.10 REST showed multi-minute impact in both rounds.** REST streaming kept completing on the broker side (lowest 42 jobs per second) but timed out far more jobs, REST long polling was at 0 to 36 jobs per second for 7 minutes.

### Interpretation

- **SM 8.7 behaves like SaaS.** Both run a standalone gateway. REST long polling has the largest impact, `minReadySeconds` spreads and reduces it, and gRPC streaming performs best.
- **SM 8.10 is worse**, and `minReadySeconds` clearly helped only with gRPC streaming. Our hypothesis on that day: with the embedded gateway, a broker restart also takes down the client connections to that pod, which we do not have with a standalone gateway. We had seen the same on SM 8.10 in an earlier experiment.

Caveats:

- One run per cluster and round, all six clusters restarted in the same minute on a shared benchmark cluster.
- The 8.7 REST streaming baseline was degraded and its backlog grew.
- Two unrelated evictions: an 8.7 gateway pod at 12:31 (round 1) and `camunda-1` of 8.10 REST long polling at 13:08 (round 2).
- Timed out jobs are counted over 12 minutes in round 1 and 30 minutes in round 2.
- Broker and client side series disagree for 8.10 REST streaming in round 2.
- The SM clusters connect without an ingress, directly to the Kubernetes Service.

## Client observability

Many of the problems were visible only in the client logs:

- The 8.7 clients on SaaS logged `429` and request limit errors during the broker restarts, and `500` and `503` errors with `minReadySeconds`. Our client metrics showed none of them, since neither the client SDK nor the 8.7 load tester exposes them. See the [issue about observability in the clients](https://github.com/camunda/camunda/issues/64528).
- The clients with long polling log warnings, for example about backpressure, regularly. This noise makes it hard to see which errors matter.
- The sent request metrics always dropped during the rolling restarts, while the processing did not always. How much the clients were affected was often unclear.

The 8.10 load tester has worker metrics (completions and message publications by outcome, pending and dropped completion trackings). They showed the overflow on 8.10 REST streaming, which the broker metrics do not show. For 8.7 we had to port them by hand.

## Found Bugs

We did not confirm a product bug in these three days. The stall of SM 8.10 with REST long polling turned out to be one, see the last section.

## Recommendations

- Set `spec.minReadySeconds` on the broker StatefulSets to reduce the impact of a rolling update. We roll it out in SaaS and look into whether it can apply to version updates as well. 90 seconds is a starting point that can likely be tuned.
- Use job streaming instead of long polling where possible. It gave more throughput and lower activation latency, and the restarts disrupted it less.
- Reduce the impact of broker restarts and leadership changes, including the time leader changes and broker bootstraps take. This is where we pay the actual price, see the [issue about leader elections during planned broker restarts](https://github.com/camunda/camunda/issues/70758).
- Make the client errors clearer. They look serious and may not be that problematic.
- Improve the observability of the clients ([issue](https://github.com/camunda/camunda/issues/64528)).

## Next steps

- Find out why SM 8.10 with REST stalls for minutes when only one broker is down at a time.
- Check whether an ingress in front of the SM cluster changes the result. The 8.7 results point to the gateway deployment rather than the ingress.
- Work out a recommendation for SM users on rolling restarts.
- Open points from SaaS: the backpressure dip of 6.5 hours over the weekend, the replaced worker pods, the accumulating process instances, the regular backpressure spikes every 2 to 5 minutes, and restarting the ingress layer.

## Open question: why does SM 8.10 REST long polling stall?

On SM 8.10 the REST long polling workers activated no job for about 6 minutes during a broker rolling restart, while two of three brokers were up, and `minReadySeconds` did not change it. The REST streaming workers on 8.10 also lost much more work than the gRPC ones. Our hypothesis on 2026-11-25 was the embedded gateway, which takes the client connections down with each broker.

The next day we found the explanation in the client: the Java REST client had no connect timeout. See [Missing client connect timeout](https://camunda.github.io/zeebe-chaos/2026/11/26/Missing-client-connect-timeout).

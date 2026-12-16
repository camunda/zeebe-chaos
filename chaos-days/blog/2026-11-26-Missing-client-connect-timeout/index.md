---
layout: posts
title:  "The missing client connect timeout"
date:   2026-11-26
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

In our [previous chaos days on rolling restarts](https://camunda.github.io/zeebe-chaos/2026/11/24/Rolling-restarts-on-SaaS-and-SM), Self-Managed (SM) 8.10 with REST long polling was by far the worst case. The job workers stopped for about 6 minutes during a rolling restart of the brokers, and `minReadySeconds` did not help. Our hypothesis was the embedded gateway: the clients lose all their connections when the brokers restart.

Today Jon and I tested that hypothesis step by step, with a standalone gateway, with the embedded gateway, with a ClusterIP Service, with a `preStop` sleep, and with a client fix we found along the way. The stall turned out to come from the Java client, not from the gateway.

<!--truncate-->

**TL;DR;**

A rolling restart of the gateways stalled REST long polling workers for about 6 minutes, although every pod was Ready, and `minReadySeconds` did not help. The cause is a missing connect timeout in the Java REST client: a connect to the address of a deleted pod waits about 127 seconds per address, and the job worker has a single poller, so it activates nothing in the meantime. A 10 second connect timeout, which is [merged](https://github.com/camunda/camunda/pull/71224) and backported to 8.8, 8.9 and 8.10, removed the stall on the standalone gateway. On the embedded gateway only the timeout together with `minReadySeconds=90` avoided it.

The [chart and table of all runs](#results-at-a-glance) have the numbers. All results are single runs (only the embedded gateway restart without the fix was repeated), with different steady phases and baselines. The differences between runs are indicative.

## Chaos Experiment

We restarted the gateways and brokers of SM 8.10 clusters under a realistic load and watched what the job workers did. The load was the `realistic` scenario at about 150 job completions per second. We changed one thing per cluster: the kind of gateway, the Kubernetes Service the clients use, the `minReadySeconds` of the brokers, a `preStop` sleep on the gateways, and the client code. Each change excludes one suspect. After every restart we looked at how long the job completions per second stayed low.

### Setup

#### Embedded and standalone gateway

SM differs from SaaS. The Camunda Helm chart deploys the orchestration cluster as one StatefulSet, and the gateway is embedded in each broker. Since 8.8 the chart has no standalone gateway deployment anymore. A rolling restart of the brokers therefore also restarts every gateway the clients talk to.

To separate the two, we added a standalone gateway through `global.extraManifests`: a Deployment `camunda-sgw` with 3 replicas and a Service in front of it. The brokers keep their embedded gateways, but they get no client traffic in that setup. The [appendix](#appendix-the-standalone-gateway-manifest) has the manifest.

```mermaid
flowchart LR
    subgraph embedded["Embedded gateway (the chart default)"]
        direction LR
        CE["Clients<br/>(starter, worker)"] --> E0["camunda-0<br/>broker + gateway"]
        CE --> E1["camunda-1<br/>broker + gateway"]
        CE --> E2["camunda-2<br/>broker + gateway"]
    end
    subgraph standalone["Standalone gateway (our test setup)"]
        direction LR
        CS["Clients<br/>(starter, worker)"] --> G0["gateway-0"]
        CS --> G1["gateway-1"]
        CS --> G2["gateway-2"]
        G0 & G1 & G2 --> B["3 brokers<br/>camunda-0, -1, -2"]
    end
```

#### Two Kubernetes Services

The Camunda Helm chart creates two kinds of Kubernetes Services for the client traffic:

- **The headless Service** (`clusterIP: None`) returns the IP addresses of all pods through DNS. The client connects to the pods directly. The load tests use it because gRPC keeps one HTTP/2 connection per client, and with one stable address all clients of a pod tend to end up on a single gateway. With the pod addresses, the connections spread across the gateways.
- **The ClusterIP Service** has one stable address, and kube-proxy forwards each new connection to a healthy pod. It balances connections, not requests, so a gRPC client still sits on one gateway pod for the lifetime of its connection. We did not check the distribution per gateway pod.

```mermaid
flowchart LR
    subgraph headless["Headless Service"]
        direction LR
        CH["Client"] -- "DNS answer:<br/>ip-1, ip-2, ip-3" --> PH1["pod 1"]
        CH --> PH2["pod 2"]
        CH --> PH3["pod 3"]
    end
    subgraph clusterip["ClusterIP Service"]
        direction LR
        CC["Client"] -- "DNS answer:<br/>one Service IP" --> VIP["Service IP<br/>(kube-proxy)"]
        VIP --> PC1["pod 1"]
        VIP --> PC2["pod 2"]
        VIP --> PC3["pod 3"]
    end
```

Kubernetes is eventually consistent here, and that is working as intended. When a pod is deleted, the process stops, the EndpointSlice is updated, kube-proxy rules and DNS answers follow, and clients keep whatever they resolved before. None of these steps happen at the same instant, so a client has to tolerate addresses that are already dead. For the first deleted gateway pod in Run B we took the timing from the Kubernetes audit log and the pod log:

| Event | Time after the pod delete |
| --- | --- |
| Pod delete | 0 s |
| Gateway process stopped | 1.2 s |
| EndpointSlice update removed the pod from the Service | 2.4 s |

The Service was about 1.2 seconds behind the process. That is fast, and it does not explain a stall of minutes by itself. It does show that the gateway stops almost at once without draining, which is what a `preStop` sleep is meant to bridge. And a client that already resolved the address does not learn about the update at all.

#### Clusters

| Cluster | Gateway | Service the clients use | Clients | Runs |
| --- | --- | --- | --- | --- |
| 1 | standalone, 3 pods | headless `camunda-sgw` | without the fix | A, B, D, E |
| 2 | standalone, 3 pods | ClusterIP `camunda-sgw` | without the fix | C |
| 3 | standalone, 3 pods | headless `camunda-sgw` | 10 s connect timeout | F |
| 4 | embedded in the 3 brokers | headless `camunda` | without the fix, then the fix | G, G2, H |
| 5 | embedded in the 3 brokers | headless `camunda` | 10 s connect timeout | I |
| 6 (from the [day before](https://camunda.github.io/zeebe-chaos/2026/11/24/Rolling-restarts-on-SaaS-and-SM)) | embedded in the 3 brokers | headless `camunda` | without the fix, built from `stable/8.10` | J |

Common to clusters 1 to 5:

- **Image:** the released `camunda/camunda:8.10.11` for brokers and gateways.
- **Brokers:** 3 pods with 4 CPU and 4 GiB each (requests equal limits), on `n2-standard-8` nodes with a 64 GiB SSD volume.
- **Standalone gateways (clusters 1 to 3):** 3 pods with 1 CPU and 1 GiB each.
- **Secondary storage:** Elasticsearch 8.18.0. Optimize and the read benchmarks were off. Identity with Keycloak, OIDC and authorizations enabled.
- **Workload:** the `realistic` scenario at about 150 job completions per second. Starter and worker use REST (`CAMUNDA_CLIENT_PREFER_REST_OVER_GRPC=true`). Job streaming is disabled (`CAMUNDA_CLIENT_WORKER_DEFAULTS_STREAM_ENABLED=false`), so the worker long polls.
- **Client DNS settings:** none. `useClientSideLoadBalancing` is not enabled, and there is no JVM DNS cache setting in the pods.
- **Load test configuration that is not the product default:** `executionMetricsExporterEnabled`, the JFR metrics flag and the consistency checks (`enablePreconditions`, `enableForeignKeyChecks`) are enabled on the brokers.

Cluster 6 ran 8.10 with embedded gateways, REST long polling and the same workload at about 153 jobs per second. Its starter and worker were built from `stable/8.10`, so without the connect timeout. We re-read its data for this post from Prometheus.

#### Client images

The load test workflow builds the starter and worker images from the dispatched branch, and tags them with the Camunda version even when a released Camunda image is used. So the clients run the client code of our branch, not the released 8.10.11 client. All clusters share the same tag. Two dispatches at the same time from different branches overwrote each other, and cluster 4 first ran the client without the fix.

We therefore checked which client each run used:

- **By digest:** the Prometheus metric `kube_pod_container_info` (label `image_id`) together with `kube_pod_start_time` shows which image digest ran when. On cluster 4 the worker ran the image without the fix until the pod was replaced at 17:13:23, and the fix afterwards. So Runs G and G2 ran without the fix, Run H with it. After that we pinned cluster 4 to the digests of the fix build.
- **By the client jar:** a digest identifies one build, not its source. Every dispatch rebuilds and pushes the images, so two builds of the fix have two digests. We read the size of the `camunda-client-java` jar in the worker pod: 3256914 bytes without the fix, 3257121 bytes with it. We checked the workers of clusters 4 (before and after the pin) and 5, not the starters, and not the worker of cluster 6.
- **Restart counters do not help.** `kube_pod_container_status_restarts_total` stays 0, since a rollout creates new pods. The digest and the pod start time are the signal.

This is a cheap check, and we will use it in every experiment that compares client builds.

#### Measurement

- **Rates:** job completions per second, at a 30 second step with a 1 minute `rate()`. Broker side from `zeebe_job_events_total` (completed), client side from the worker metric `worker_job_completions_total`.
- **Baseline:** the rate in the steady phase before the first restart, about 150 to 155 per second. Run H started at about 170 per second because of a backlog (see below). Percentages in the tables are relative to the run's own baseline.
- **Lowest sample:** the lowest 30 second sample after the restart started.
- **Stall:** consecutive samples at or near 0 per second for minutes. **Dip:** lower samples that do not reach zero.
- **Procedure:** a steady phase (10 minutes, except in Run C and Run H), then `kubectl rollout restart` of the broker StatefulSet, 10 minutes of observation, then a rollout restart of the gateway Deployment and another 10 minutes. On the embedded gateway there is only the broker restart. For `minReadySeconds` we patched the StatefulSet: `kubectl patch sts camunda -p '{"spec":{"minReadySeconds":90}}'`.
- **Times:** CET (UTC+1).

### Expected

The rolling restart of the brokers is absorbed by the replication, and the job workers see a short dip while the leaders move. A restart of the gateways should be absorbed by the clients, which retry on another address. Compared with the embedded gateway, the standalone gateway should take the gateway restart out of the broker restart.

### Actual

The chart shows the job completions per second of all nine runs: broker side solid, client side dashed. The top two rows are the six runs with clients without the fix, the bottom row the three runs with the 10 second connect timeout. Blue titles are standalone gateways, purple titles embedded gateways. The grey areas mark the restarts, and the dotted line is the load of about 150 jobs per second. Values above it are catch-up of jobs that piled up. The x axis counts minutes from the start of the first restart. The chart's percentages are relative to 150 per second, so they differ by 1 to 2 points from the tables below.

![Job completions per second of all nine runs, without (top two rows) and with the 10 second connect timeout (bottom row)](restart-comparison-3col.png)

| Run | Gateway, Service | Change under test | Broker restart, lowest sample (broker / client) | Gateway restart |
| --- | --- | --- | --- | --- |
| A | standalone, headless | brokers `minReadySeconds=90` | 39% / 89% | stall of about 6 min |
| B | standalone, headless | none | 3% / 16% | stall of about 6 min |
| C | standalone, ClusterIP | ClusterIP Service | 31% / no dip (lowest 142/s) | no stall, lowest 94% / 94% |
| D | standalone, headless | gateways with a 5 s `preStop` sleep | not run | stall of about 6 min, same as without |
| F | standalone, headless | clients with a 10 s connect timeout | 50% / 82% | dip of about 2 min, lowest 52% / 56% |
| G | embedded, headless | none | 0% / 0%, about 6.5 min at zero | part of the broker restart |
| G2 | embedded, headless | none, repeat of G with socket sampling | 0% / 0%, about 6.5 min at zero | part of the broker restart |
| H | embedded, headless | clients with a 10 s connect timeout | 5% / 7%, about 8 min at 30 to 40% | part of the broker restart |
| I | embedded, headless | 10 s connect timeout and brokers `minReadySeconds=90` | 22% / 30%, no stall | part of the broker restart |
| J | embedded, headless | brokers `minReadySeconds=90` | 0 to 36/s for about 7 min | part of the broker restart |

#### Run A: standalone gateway, brokers with `minReadySeconds=90`

Cluster 1. Steady phase from 12:34:14, broker restart 12:44:14 to 12:49:58, gateway restart 12:59:58 to 13:02:18, end 13:12:18. Baseline about 155/s.

| Phase | Broker side | Client side |
| --- | --- | --- |
| Broker restart, `camunda-2` (12:44:14) | low 101/s (65%) at 12:44:30, recovered by 12:45:30 | low 140/s (89%) |
| Broker restart, `camunda-1` (12:46:48) | low 98/s (62%) at 12:47:00, recovered by 12:48:00 | low 148/s (94%) |
| Broker restart, `camunda-0` (12:49:23) | low 61/s (39%) at 12:49:30, recovered by 12:50:00 | low 146/s (93%) |
| Gateway restart, all three gateways | 0/s from 13:02:00 to 13:07:30 | 0/s from 13:02:00 to 13:07:30 |

- **Broker restart:** with 90 seconds between pods each pod cost one or two samples. The client side stayed at 89% or above, so the clients saw almost nothing.
- **Gateway restart:** the samples were at zero from 13:02:00 to 13:07:30. Counting the drop before and the ramp after, the workload was affected from 13:01:30 to 13:08:00, about 6 minutes. Then it recovered with a catch-up to about 230/s. All 8 pods were Ready the whole time, so this is not a broker problem.

#### Run B: standalone gateway, plain rolling restart

Cluster 1, `minReadySeconds` patched back to 0. Steady phase from 13:38:34, broker restart 13:48:34 to 13:51:14, gateway restart 14:01:14 to 14:03:15, end 14:13:15. Baseline about 153/s.

| Phase | Broker side | Client side |
| --- | --- | --- |
| Broker restart, 3 pods | 36% at 13:49:00, 52/s at 13:50:00, **low 5/s (3%) at 13:50:30**, 36/s at 13:51:00, then a catch-up to 245/s at 13:52:00 | 115/s (75%) at 13:50:00, **low 24/s (16%) at 13:50:30**, then 148/s, catch-up to 229/s |
| Gateway restart, all three gateways | 0/s from 14:03:30 to 14:09:00, back at baseline by 14:10:30 | 0/s from 14:03:00 to 14:09:00 |

- **Broker restart:** against Run A, the lowest broker sample is 3% instead of 39%, and the lowest client sample 16% instead of 89%. Without the delay the next pod went down as soon as the previous one was Ready, so two brokers were likely unavailable together around 13:50:30. We did not check the overlap in the logs.
- **Gateway restart:** the same 6 minute stall as in Run A. That was expected, because `minReadySeconds` was only set on the broker StatefulSet.
- **What the starter logged at the end of the stall:** at 14:08:44, `HttpHostConnectException: Connect to http://camunda-sgw:8080 [camunda-sgw/<ip1>, camunda-sgw/<ip2>, camunda-sgw/<ip3>] failed: Connection timed out (connect failed)`. The three addresses are the gateway pods from before the restart, so DNS was not stale before the restart. These pods were deleted within about 90 seconds (14:01:15 to 14:02:33), and nothing answers on the address of a deleted pod, so the connect attempts hang instead of failing fast.

#### Run C: ClusterIP Service

Cluster 2, identical to cluster 1 except for a normal ClusterIP Service (no `clusterIP: None`). The steady phase before the restart was only 2 minutes. Steady phase from 13:49:20, broker restart 13:51:20 to 13:53:47, gateway restart 14:03:47 to 14:05:41, end 14:15:41. Baseline about 150/s.

| Phase | Broker side | Client side |
| --- | --- | --- |
| Broker restart, 3 pods | 60/s (39%) at 13:52:00, 96/s at 13:52:30, **low 48/s (31%) at 13:53:00**, 103/s at 13:53:30, baseline at 13:54:00 | no dip, lowest 142/s |
| Gateway restart, all three gateways | **no stall**, lowest 136/s (94%) at 14:05:00 | lowest 141/s (94%) at 14:05:00 |

- **Gateway restart:** the same rollout as in cluster 1 cost one 30 second sample of about 6%, against a 6 minute stall with the headless Service. kube-proxy always forwards a new connection to a live pod.
- **Broker restart:** the broker side dipped to 31%, the client side did not dip. Run B (headless, same setting) went to 3% and 16%. With a single run and a shorter steady phase, we treat that difference with care.
- **Client side in the chart:** the dashed line of Run C starts at about 30/s at the left edge. That is the end of the cluster start, before the 2 minute steady phase, not part of the restart. The lowest client sample during the restarts was 142/s.
- **Cost of the ClusterIP Service:** none visible at this load, the throughput matches the headless clusters. The load distribution across the gateways we did not check.

#### Run D: gateways with a `preStop` sleep of 5 seconds

Cluster 1. We added `lifecycle.preStop.sleep.seconds: 5` to the gateway container with `kubectl patch deploy camunda-sgw` at 15:13:06. That patch rolled the gateways once, with old pods that had no sleep (15:13:06 to 15:15:30). After a 10 minute steady phase we measured a gateway restart with pods that have the sleep, 15:26:02 to 15:27:52, and observed until 15:37:52.

| Phase | Broker side | Client side |
| --- | --- | --- |
| Patch rollout, old pods without the sleep | 0/s from 15:15:30 to 15:21:00, back at baseline by 15:22:00 | 0/s from 15:15:00 to 15:21:00 |
| Measured restart, pods with the sleep | 1/s or less from 15:28:00 to 15:34:00, back at baseline by 15:35:00 | same |

Both rollouts stopped the workload for about 6 minutes, the sleep changed nothing for this stall. It keeps the old pod alive 5 seconds longer, but the clients still try the addresses of the deleted pods once they are gone. In the chart, Run D starts at an elevated rate, because the steady phase was still catching up on the backlog from the patch rollout.

#### Run E: the sockets of the worker during a gateway restart

Cluster 1, gateways with the `preStop` sleep. During a gateway rolling restart (15:39:41 to 15:41:27) we read the `/proc/net/tcp` table of the worker pod and the starter pod every few seconds with `kubectl exec`. We call the addresses of the three old gateway pods old-1, old-2 and old-3.

| Time | Worker sockets | Starter sockets |
| --- | --- | --- |
| 15:38 (before) | about 30 established to the gateways, none in `SYN_SENT` | 1 established, 3 in `SYN_SENT` to an address of no current gateway |
| 15:40:20 | **5 in `SYN_SENT` to old-3**, a gateway pod that had just been deleted | up to 9 in `SYN_SENT` to old-3 at 15:40:52 |
| 15:40:27 | 0 established to any gateway | 1 established |
| 15:42:38 | 5 in `SYN_SENT`, now to old-2 (2) and old-1 (3), both deleted | 9 in `SYN_SENT` to the old addresses |
| 15:44:54 | still 5 in `SYN_SENT` to the old addresses | 9 in `SYN_SENT` |
| 15:47:11 | 30 established to the new gateways, none in `SYN_SENT` | 4, down to 0 by 15:47:38 |

- **What this shows:** the worker lost all its connections within seconds of the first gateway going away. Its new connections went to the addresses of deleted pods and stayed in `SYN_SENT`. It moved on to the next old address in waves, at about 15:40:20, 15:42:38 and 15:44:54. At 15:47:11 it had 30 established connections again, so the stall lasted from about 15:40:20 to 15:47:11, close to 7 minutes.
- **Wave spacing:** the waves are 136 to 138 seconds apart in our samples, a bit more than the 127 seconds the Linux SYN retries take (see below). With samples every few seconds we cannot say where the difference comes from.
- **Not shown:** which of the worker's 5 stuck connects was the job activation. One stuck poll is enough to stop all activations (see below).
- **Not examined:** the starter's 3 sockets in `SYN_SENT` to an unknown address before the restart.

#### Run F: standalone gateway, clients with a 10 second connect timeout

Cluster 3, identical to cluster 1 except for the client code: starter and worker contain the connect timeout fix, which sets a connect timeout of 10 seconds in `HttpClientFactory`. Steady phase from 15:46:19, broker restart 15:56:19 to 15:59:10, gateway restart 16:09:10 to 16:10:57, end 16:20:57. Baseline about 150/s. Same sequence as Run B.

| Phase | Broker side | Client side |
| --- | --- | --- |
| Broker restart, 3 pods | 75/s (50%) at 15:58:00, back at baseline at 15:59:00 | lowest 119/s (82%) at 15:58:00 |
| Gateway restart, all three gateways | **low 78/s (52%) at 16:10:30**, 116/s and 119/s at 16:11:00 and 16:11:30, baseline again at 16:12:00 | **low 84/s (56%) at 16:10:30**, 101/s at 16:11:30, baseline again at 16:12:00 |

- **Gateway restart:** against Run B (same steps, 6 minutes at zero) the stall is gone. A dip of about 2 minutes is left, with at least 52% of the baseline, followed by a catch-up above the baseline.
- **Broker restart:** noisy, 50% on the broker side and 82% on the client side at worst. A second dip to about 70% at 16:01:00 to 16:01:30, after the restart had ended, we did not examine.

#### Runs G and G2: embedded gateway, clients without the fix

Cluster 4 before the pin, so the worker without the fix. Steady phase from 16:33:46, broker restart 16:43:46 to 16:46:56, end 16:56:56. Baseline about 153/s.

| Phase | Broker side | Client side |
| --- | --- | --- |
| Broker restart, 3 pods | 56/s at 16:44:30, 16/s at 16:45:00, **about 0 from 16:45:30 to 16:51:30**, 57/s at 16:52:00, then 220/s | 46/s at 16:45:00, **0 from 16:45:30 to 16:51:30** |

- **Stall:** 13 samples at zero, about 6.5 minutes, with no warning or error in the starter and worker logs.
- **Run G2** repeated the restart with socket sampling (16:59:53 to 17:03:03), with the same client. Broker side 3/s at 17:01, about 0 until 17:07, 70/s at 17:08. Client side 86/s at 17:01, 0 from 17:02 to 17:07, 115/s at 17:08. So the zero of about 6.5 minutes reproduced. The worker held connects in `SYN_SENT` to old broker addresses, one old address after the other (about 17:00:26, 17:02:42 and 17:04:54), with no established connection in between, until 17:07:09. That is the same pattern as Run E.

So for clients without the fix, the embedded gateway behaves like the standalone gateway behind a headless Service: about 6 to 6.5 minutes at zero.

#### Run H: embedded gateway, clients with a 10 second connect timeout

Cluster 4 pinned to the fix image (jar of 3257121 bytes checked in the pod). Steady phase of 7 minutes, broker restart 17:20:49 to 17:24:56, end 17:34:56.

The rate before the restart was about 170/s, above the load of about 150/s. The replacement of the worker and starter at 17:13 had stopped the workload for a moment, and the backlog was still being caught up (230 to 245/s from 17:15 to 17:19, 170/s at 17:19 to 17:20). So Run H started with a small backlog, which may influence the plateau after the restart.

| Phase | Broker side | Client side |
| --- | --- | --- |
| Broker restart, 3 pods | 60/s at 17:21:00, 45 to 70/s until 17:24:00, **low 10/s (5%) at 17:25:00**, 48 to 134/s until 17:27:30, baseline again at 17:29:30 | 138/s at 17:21:30, **about 65 to 70/s from 17:22:00 to 17:24:00**, **low 15/s (7%) at 17:24:30 to 17:25:00**, about 70/s until 17:27:30, baseline with a catch-up spike at 17:29:00 |

- **Compared with Run G:** the workload never sat at zero for minutes. It ran at about 30 to 40% for several minutes, with one short dip to 5 to 7%. The total impact lasted about 8 minutes, so it was not shorter than in Run G.
- **Not investigated:** why the throughput stays at about 40% for minutes, and what the dip at 17:24:30 is.

#### Run I: embedded gateway, connect timeout and `minReadySeconds=90`

Cluster 5, clients with the fix, brokers patched to `minReadySeconds=90`. Steady phase from 16:49:37, broker restart 16:59:37 to 17:05:21, end 17:15:21. Baseline about 150/s.

| Phase | Broker side | Client side |
| --- | --- | --- |
| Broker restart, 3 pods | low 32/s (22%) at 17:01:00, 80/s (54%) at 17:03:00, 104/s (70%) at 17:05:00, each followed by a catch-up above the baseline | low 46/s (30%) at 17:00:30, 83/s (54%) at 17:02:30, 115/s (75%) at 17:05:30 |

No stall. Each pod cost one or two samples, and the throughput came back within a minute.

#### Run J: embedded gateway, `minReadySeconds=90`, clients without the fix

Cluster 6, from the [day before](https://camunda.github.io/zeebe-chaos/2026/11/24/Rolling-restarts-on-SaaS-and-SM) (2026-11-25, round 2). Baseline about 153/s. The flag was set, then the restart started at 13:57:28. The pods restarted at 13:57:29 (`camunda-2`), about 14:00:45 (`camunda-1`) and 14:03:15 (`camunda-0`). This run has 1 minute values:

| Time | 13:47 to 13:57 (before) | 13:58 | 13:59 | 14:00 | 14:01 | 14:02 | 14:03 | 14:04 | 14:05 | 14:06 | 14:07 | 14:08 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Completed jobs/s (broker side) | 153 | 26 | 2 | 5 | 9 | 0 | 21 | 36 | 0 | 61 | 232 | 214 |

- **No improvement from the flag alone:** 0 to 36 jobs per second from 13:59 to 14:05, about 7 minutes, then a catch-up to 232/s. Without the flag (round 1 of that day) the workload had no completions for about 7 minutes as well, because there were no activations at all.
- **Confounded after 14:08:** `camunda-1` was evicted by the node taint manager at about 14:08:04 and could not be scheduled for about 1.5 minutes. Values from 14:09 on are not part of the comparison (the green line in the chart).
- **Different setup path:** another day, another cluster, client image from `stable/8.10` whose jar we did not check.

#### All four combinations on the embedded gateway

| Clients | `minReadySeconds=0` | `minReadySeconds=90` |
| --- | --- | --- |
| without the fix | Runs G and G2: 0 for about 6.5 min (the day before: about 7 min) | Run J: 0 to 36/s for about 7 min |
| with the 10 s connect timeout | Run H: 30 to 40% for about 8 min | Run I: no stall, lowest 22% |

The flag spaces the pod restarts, but every restarted gateway leaves dead addresses behind, so a client without a connect timeout still sits in connect for minutes after the first pod. The timeout makes a dead address fail fast, and the flag keeps the next gateway from going down before the client has recovered. Only the two together avoided the stall in these runs.

Caveats: each cell is one run (G is two), Run J ran on another day with a client built from `stable/8.10`, and Run H started with a backlog.

#### Rollout time

`minReadySeconds=90` makes the rollout wait 90 seconds after each pod is Ready before it replaces the next one. The broker restarts took:

| Run | `minReadySeconds` | Broker rollout |
| --- | --- | --- |
| A | 90 | 5:44 |
| I | 90 | 5:44 |
| B | 0 | 2:40 |
| C | 0 | 2:27 |
| F | 0 | 2:51 |
| G, G2 | 0 | 3:10 |
| H | 0 | 4:07 |

So the flag roughly doubles the rollout, from about 2.5 to 3 minutes to 5:44. Why Run H took 4:07 we did not examine.

#### Which run was best?

There is no single best run, because the runs differ in more than one setting and were not repeated:

- **Gateway restart:** Run C (ClusterIP) had the smallest impact, one sample at 94%. Run F (headless, with the fix) was next with a dip to 52%.
- **Broker restart on the standalone gateway:** Run A (`minReadySeconds=90`, no fix) had the highest client side low (89%), Run F the highest broker side low (50%).
- **Embedded gateway:** Run I is the only run without a stall.

## Root cause

```mermaid
sequenceDiagram
    participant W as Job worker (single poller)
    participant H as REST client
    participant D as Dead pod addresses
    participant G as Live gateway
    Note over W,G: rolling restart deletes the gateway pods the client resolved
    W->>H: activate jobs (long poll)
    H->>D: connect to old address 1
    Note over H,D: no answer, SYN retries for about 127 s
    H->>D: connect to old address 2
    Note over H,D: about 127 s
    H->>D: connect to old address 3
    Note over H,D: about 127 s
    H-->>W: connect failed after about 6.3 min
    W->>H: next poll, resolves the new addresses
    H->>G: connect
    G-->>W: jobs
```

The chain, supported by Runs B, E, F and G2:

1. **The rolling restart deletes the pods behind the addresses the client resolved.** Nothing answers on the address of a deleted pod, so a connect does not fail with a reset but hangs.
2. **The Java REST client had no connect timeout.** `HttpClientFactory` only set a response timeout, and the response timeout starts once the connection exists. So the connect waits until the operating system gives up.
3. **Linux gives up after about 127 seconds.** In the worker pod `tcp_syn_retries` is 6, the default (see the [tcp man page](https://man7.org/linux/man-pages/man7/tcp.7.html)). The retries back off from 1 second and double, so 1 + 2 + 4 + 8 + 16 + 32 + 64 seconds is about 127 seconds.
4. **The client tries the resolved addresses one after the other.** With 3 dead addresses, one request can hang about 6.3 minutes. The stall in Run B ran from about 14:02:20 until the starter's error at 14:08:44.
5. **The job worker has a single poller.** `JobWorkerImpl` holds one claimable job poller, released only when a poll succeeds or fails. A poll stuck in connect keeps it, so no other activation starts, and with no activation there are no completions.

The other runs fit the chain. With the ClusterIP Service kube-proxy always points at a live pod, so there is no stall (Run C). A `preStop` sleep keeps the old pod alive a few seconds longer but does not stop the clients from trying it after it is gone (Run D). A 10 second connect timeout makes each dead address cost 10 seconds instead of 127 (Run F).

### Can a DNS cache setting help?

The DNS cache can be configured, but it is not the bottleneck here:

- The Java client has `useClientSideLoadBalancing` (`camunda.client.useClientSideLoadBalancing`, default `false`). When enabled, gRPC uses `dns:///` with `round_robin`, and REST uses a randomizing DNS resolver with a 1 second connection time to live, which forces frequent re-resolution.
- The JVM caches lookups itself. The security property `networkaddress.cache.ttl` (or `-Dsun.net.inetaddr.ttl`) sets it. The JDK default is 30 seconds without a security manager, from the JDK documentation, not checked in the pod.
- Neither changes the connect attempts to addresses that are already dead. Only a connect timeout does.

### Why gRPC and the starter are less affected

This part comes from reading the code, we did not measure it.

- **gRPC has a connect timeout, the REST client had none.** grpc-netty sets no connect timeout itself, so Netty's default of 30 seconds per address applies (`DefaultChannelConfig.DEFAULT_CONNECT_TIMEOUT = 30000`). We checked this in grpc-netty 1.82.2 and netty-transport 4.2.17, not in the versions the client pins (1.85.1 and 4.2.19). The Java client does not expose the setting, see the [gRPC issue](https://github.com/camunda/camunda/issues/71330).
- **gRPC uses one connection by default.** The channel is built with `forAddress`, so one multiplexed HTTP/2 connection, and a new connect is only needed when it breaks. With `useClientSideLoadBalancing` it uses `dns:///` with `round_robin`, one subchannel per resolved address. The REST client pools up to 100 connections per route and shuffles the resolved addresses on each new connect (`RandomizedDnsResolver`), so each replacement connection can pick a dead address.
- **The starter has many requests in flight.** It creates instances at a fixed rate, with up to `maxInFlightRequests` requests in flight. A request hangs only when its connect picks a dead address first, the others use pooled connections or live addresses. The worker has exactly one outstanding poll, so one hung connect stops all activation.
- **gRPC is not free either.** In earlier load tests on 8.10 with embedded gateways (not part of this post, not reproduced here) we saw gRPC long polling go to 0 for about 3 minutes and job streaming drop to 17 PI/s during a restart. We did not separate the client side from the broker side there.

### Open questions

- **The remaining dip of about 2 minutes in Run F.** With 3 old addresses and a 10 second connect timeout one poll can still lose up to 30 seconds. The rest we did not examine.
- **The plateau at 30 to 40% in Run H**, and its dip at 17:24:30.
- **The second dip in Run F** at 16:01, after the broker restart had ended.

## Found Bugs

- [The Java client REST path has no connect timeout](https://github.com/camunda/camunda/issues/71329), so one dead pod address stalls the job worker for minutes. The [fix](https://github.com/camunda/camunda/pull/71224) is merged into main. It adds a connect timeout of 10 seconds by default, configurable with `CamundaClientBuilder#connectTimeout(Duration)`, the property `camunda.client.connectTimeout`, the environment variable `CAMUNDA_CONNECT_TIMEOUT`, and `camunda.client.connect-timeout` in the Spring Boot starter. The timeout applies per resolved address, so with N dead addresses one request can still take N times 10 seconds. It also limits the TLS handshake that follows, which had a 3 minute limit before.
- [The gRPC connect timeout is not configurable](https://github.com/camunda/camunda/issues/71330), and gRPC job workers lose throughput for minutes during planned restarts. Whether that is the client side or the broker side is open.

Not a bug in the product, but a trap for our load tests: without a released `orchestration-tag`, the load test workflow builds the Camunda image from the branch. Brokers running main code against Elasticsearch 8.18.0 failed the schema initialization (`Failed to check existence of index ... status: 400`), because the client of main sends the compatibility header for version 9 (`compatible-with=9`). A HEAD request on the index with `compatible-with=9` returns 400, with `compatible-with=8` 404. The brokers stayed not Ready and the exporter retried more than 280 times. We used the released 8.10.11 image instead.

## Recommendations and next steps

- **Ship the client connect timeout.** The REST fix is merged. Ideally gRPC gets the same, a configurable connect timeout instead of Netty's fixed 30 seconds.
- **Set `minReadySeconds` in SM as well.** It improved the broker restart on the standalone gateway on its own (Run A against Run B), and on the embedded gateway together with the client fix (Run I). The price is a rollout of about twice the time.
- **Consider a standalone gateway as an optional SM deployment**, enabled by a flag. It splits the responsibilities of gateway and broker, and a broker restart then no longer restarts the gateways the clients talk to.
- **Look into a `preStop` configuration for the SM gateway pods.** We rolled one out to SaaS after we found connection issues with deleted gateway pods on node preemption. On its own it did not change this stall (Run D), so it complements the connect timeout, it does not replace it.

## Appendix: the standalone gateway manifest

The manifest of the standalone gateway as an extra manifest, condensed to the parts that matter. It is a headless Service `camunda-sgw` (the ClusterIP cluster removed `clusterIP: None`) and a Deployment `camunda-sgw` with 3 replicas:

```yaml
apiVersion: v1
kind: Service
metadata:
  name: camunda-sgw
spec:
  clusterIP: None # headless; removed for the ClusterIP cluster
  selector:
    app: camunda-sgw
  ports:
    - { name: grpc, port: 26500, targetPort: 26500 }
    - { name: http, port: 8080, targetPort: 8080 }
    - { name: server, port: 9600, targetPort: 9600 }
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: camunda-sgw
spec:
  replicas: 3
  selector:
    matchLabels:
      app: camunda-sgw
  template:
    metadata:
      labels:
        app: camunda-sgw
    spec:
      serviceAccountName: camunda
      containers:
        - name: gateway
          # same image as the brokers
          image: "{{ .Values.orchestration.image.registry }}/{{ .Values.orchestration.image.repository }}:{{ .Values.orchestration.image.tag }}"
          command: ["/usr/local/camunda/bin/gateway"]
          env:
            # the mounted broker config would activate the broker profile
            - name: SPRING_PROFILES_ACTIVE
              value: consolidated-auth
            # the mounted broker config binds an empty node id to an int
            - name: VALUES_ORCHESTRATION_NODE_ID
              value: "100"
            - name: ZEEBE_GATEWAY_CLUSTER_MEMBERID
              valueFrom: { fieldRef: { fieldPath: metadata.name } }
            - name: ZEEBE_GATEWAY_CLUSTER_HOST
              valueFrom: { fieldRef: { fieldPath: status.podIP } }
            - name: CAMUNDA_CLUSTER_NETWORK_ADVERTISEDHOST
              valueFrom: { fieldRef: { fieldPath: status.podIP } }
            - name: VALUES_ORCHESTRATION_CLIENT_SECRET
              valueFrom:
                secretKeyRef:
                  name: camunda-credentials
                  key: orchestration-security-authentication-oidc-secret
            - name: JAVA_TOOL_OPTIONS
              value: "-XX:MaxRAMPercentage=50.0 -XX:+ExitOnOutOfMemoryError"
            - name: SPRING_CONFIG_ADDITIONALLOCATION
              value: /usr/local/camunda/config/application.yml,optional:/usr/local/camunda/config/application-override.yml
          ports:
            - { containerPort: 26500, name: grpc }
            - { containerPort: 26502, name: internal }
            - { containerPort: 8080, name: http }
            - { containerPort: 9600, name: server }
          readinessProbe:
            httpGet: { path: /actuator/health/readiness, port: 9600 }
            initialDelaySeconds: 30
            periodSeconds: 10
            failureThreshold: 6
            timeoutSeconds: 2
          resources:
            requests: { cpu: 1000m, memory: 1Gi }
            limits: { cpu: 1000m, memory: 1Gi }
          volumeMounts:
            # the broker ConfigMap, mounted as application.yaml, application.yml and application-override.yml
            - { name: config, mountPath: /usr/local/camunda/config/application.yml, subPath: application.yml }
      volumes:
        - name: config
          configMap: { name: camunda-configuration }
```

Things to know when you copy this:

- **The gateway reuses the broker configuration.** It mounts the ConfigMap `camunda-configuration` and the secret `camunda-credentials`, which only works with the release name and `fullnameOverride` set to `camunda`.
- **Two overrides are needed.** The mounted broker `application.yaml` activates the broker profile and binds an empty node id to an int, so the gateway sets `SPRING_PROFILES_ACTIVE=consolidated-auth` and `VALUES_ORCHESTRATION_NODE_ID=100`. The `StandaloneGateway` main class sets the profiles `gateway,standalone` itself.
- **Legacy property warnings are cosmetic.** `ZEEBE_GATEWAY_CLUSTER_HOST` and `ZEEBE_GATEWAY_CLUSTER_MEMBERID` should be `CAMUNDA_CLUSTER_NETWORK_HOST` and `CAMUNDA_CLUSTER_GATEWAY_ID`.
- **The gateways also run the schema initialization.** It retried 6 times on start and then stopped. Whether that races with the exporter we did not verify.
- **The rollout strategy is the default `RollingUpdate`** (`maxSurge 25%`, `maxUnavailable 25%`). For 3 replicas one new pod comes first and none goes down before. A new pod was Ready after about 30 seconds.

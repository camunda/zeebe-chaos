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

The load test workflow tags the starter and worker images with the Camunda version, so two dispatches from different branches overwrote each other once. We checked the image digest of every run (`kube_pod_container_info` and `kube_pod_start_time`) and the size of the `camunda-client-java` jar in the worker pod, so each run is assigned to the client it really ran. Details are in the [pull request](https://github.com/camunda/camunda/pull/71224).

#### Measurement

- **Rates:** job completions per second, at a 30 second step with a 1 minute `rate()`. Broker side from `zeebe_job_events_total` (completed), client side from the worker metric `worker_job_completions_total`.
- **Baseline:** the rate in the steady phase before the first restart, about 150 to 155 per second. Run H started at about 170 per second because of a backlog. Percentages are relative to the run's own baseline.
- **Lowest sample:** the lowest 30 second sample after the restart started.
- **Stall:** consecutive samples at or near 0 per second for minutes. **Dip:** lower samples that do not reach zero.
- **Procedure:** a steady phase (10 minutes, except in Run C and Run H), then `kubectl rollout restart` of the broker StatefulSet, 10 minutes of observation, then a rollout restart of the gateway Deployment and another 10 minutes. On the embedded gateway there is only the broker restart. For `minReadySeconds` we patched the StatefulSet: `kubectl patch sts camunda -p '{"spec":{"minReadySeconds":90}}'`.
- **Times:** CET (UTC+1).

### Expected

The rolling restart of the brokers is absorbed by the replication, and the job workers see a short dip while the leaders move. A restart of the gateways should be absorbed by the clients, which retry on another address. Compared with the embedded gateway, the standalone gateway should take the gateway restart out of the broker restart.

### Actual

We ran ten runs on six clusters. The [results at a glance](#results-at-a-glance) show all of them in one chart and one table. The steps after it [explain how we got there](#how-we-got-there): each run excluded one suspect, until we looked at the client.

#### Results at a glance

The chart shows the job completions per second of all nine runs: broker side solid, client side dashed. The top two rows are the six runs with clients without the fix, the bottom row the three runs with the 10 second connect timeout. Blue titles are standalone gateways, purple titles embedded gateways. The grey areas mark the restarts, and the dotted line is the load of about 150 jobs per second. Values above it are catch-up of jobs that piled up. The x axis counts minutes from the start of the first restart. The chart's percentages are relative to 150 per second, so they differ by 1 to 2 points from the numbers below.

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

#### How we got there

We read the table as a chain of suspects that we excluded one after the other.

##### Step 1: Is it the broker restart? (Runs A and B)

We started with the standalone gateway, so that the gateway restart is separate from the broker restart. The broker restart without `minReadySeconds` (Run B) went down to 3% on the broker side and 16% on the client side. Without the delay the next pod went down as soon as the previous one was Ready, so two brokers were likely unavailable together. We did not check the overlap in the logs. With `minReadySeconds=90` (Run A) each pod cost one or two samples, and the client side stayed at 89% or above.

Then we restarted the three gateways. Both runs stalled for about 6 minutes, with 0 jobs per second, while all 8 pods were Ready the whole time. That was expected for Run A, because `minReadySeconds` was only set on the broker StatefulSet. So the stall is not a broker problem, and the delay between pods does not help against it.

##### Step 2: Is it the Service? (Run C)

The cluster for Run C is identical, except for a ClusterIP Service in front of the gateways. The same gateway restart cost one 30 second sample of about 6% (lowest 94% on both sides), against 6 minutes at zero with the headless Service. kube-proxy always forwards a new connection to a live pod, and the client only sees one address. So the stall comes from the pod addresses the client resolves with the headless Service.

The caveats: it is a single run, with a steady phase of only 2 minutes, and the broker restart in this run behaved differently from Run B (31% on the broker side, no dip on the client side), which we treat with care. We did not check the load distribution across the gateways, and we saw no cost of the ClusterIP Service at this load.

##### Step 3: Is the gateway stopping without draining? (Run D)

The timing table above shows the gateway stops 1.2 seconds after the delete, without draining. So we added a `preStop` sleep of 5 seconds (`lifecycle.preStop.sleep.seconds: 5`) to the gateway container. Both rollouts stopped the workload for about 6 minutes, the one with old pods (the patch itself) and the measured one with the sleep. It keeps the old pod alive 5 seconds longer, but the clients still try the addresses of the deleted pods once they are gone.

##### Step 4: What does the client do during the stall? (Runs B and E)

At the end of the stall in Run B the starter logged `HttpHostConnectException: Connect to http://camunda-sgw:8080 [camunda-sgw/<ip1>, camunda-sgw/<ip2>, camunda-sgw/<ip3>] failed: Connection timed out (connect failed)`. The three addresses are the gateway pods from before the restart, so DNS was not stale before the restart. These pods were deleted within about 90 seconds, and nothing answers on the address of a deleted pod, so the connect attempts hang instead of failing fast.

In Run E we read the `/proc/net/tcp` table of the worker pod every few seconds during a gateway restart:

- **Before:** about 30 established connections to the gateways, none in `SYN_SENT`.
- **15:40:20:** within seconds of the first gateway going away, the worker had no established connection to any gateway, and 5 in `SYN_SENT` to a pod that had just been deleted.
- **Waves:** it moved on to the next old address at about 15:42:38 and 15:44:54, 136 to 138 seconds apart in our samples. That is a bit more than the 127 seconds the Linux SYN retries take (see below). With samples every few seconds we cannot say where the difference comes from.
- **15:47:11:** 30 established connections to the new gateways. The stall lasted from about 15:40:20 to 15:47:11, close to 7 minutes.

We did not show which of the worker's 5 stuck connects was the job activation. One stuck poll is enough to stop all activations (see the root cause). The starter had 3 sockets in `SYN_SENT` to an unknown address before the restart, which we did not examine.

This moved the suspicion from the gateway to the client: it keeps trying dead addresses for minutes.

##### Step 5: A connect timeout in the client (Run F)

Run F is the cluster of Run B with a client that has a connect timeout of 10 seconds (the fix we describe below). The gateway restart no longer stalled. A dip of about 2 minutes was left, with at least 52% of the baseline on the broker side and 56% on the client side, followed by a catch-up above the baseline. The broker restart in the same run was noisy: 50% on the broker side and 82% on the client side at worst. A second dip to about 70% at 16:01:00 after the restart had ended we did not examine.

##### Step 6: The embedded gateway (Runs G to J)

On the embedded gateway the broker restart is also the gateway restart. Without the fix (Runs G and G2, the second one with socket sampling) the workload sat at about 0 for about 6.5 minutes, with no warning or error in the starter and worker logs. The worker held connects in `SYN_SENT` to old broker addresses, one old address after the other, the same pattern as in Run E. So for clients without the fix, the embedded gateway behaves like the standalone gateway behind a headless Service.

All four combinations of the client and `minReadySeconds`:

| Clients | `minReadySeconds=0` | `minReadySeconds=90` |
| --- | --- | --- |
| without the fix | Runs G and G2: 0 for about 6.5 min (the day before: about 7 min) | Run J: 0 to 36/s for about 7 min |
| with the 10 s connect timeout | Run H: 30 to 40% for about 8 min | Run I: no stall, lowest 22% |

The flag spaces the pod restarts, but every restarted gateway leaves dead addresses behind, so a client without a connect timeout still sits in connect for minutes after the first pod. The timeout makes a dead address fail fast, and the flag keeps the next gateway from going down before the client has recovered. Only the two together avoided the stall in these runs.

Caveats:

- Each cell is one run (G is two).
- Run J ran on another day with a client built from `stable/8.10` whose jar we did not check. From 14:08 on it is confounded, because `camunda-1` was evicted by the node taint manager and could not be scheduled for about 1.5 minutes, so we left those values out.
- Run H started at about 170 per second with a small backlog from the replacement of the worker and starter shortly before. Why it stays at 30 to 40% for minutes we did not investigate.

The flag also costs time. It makes the rollout wait 90 seconds after each pod is Ready, so the broker rollout took 5:44 with it (Runs A and I) against about 2.5 to 3 minutes without (2:27 to 3:10 in Runs B, C, F, G and G2). Run H took 4:07, which we did not examine.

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

- [The Java client REST path has no connect timeout](https://github.com/camunda/camunda/issues/71329), so one dead pod address stalls the job worker for minutes. The [fix](https://github.com/camunda/camunda/pull/71224) is merged into main and backported to [8.8](https://github.com/camunda/camunda/pull/72187), [8.9](https://github.com/camunda/camunda/pull/72188) and [8.10](https://github.com/camunda/camunda/pull/72189). It adds a connect timeout of 10 seconds by default, configurable with `CamundaClientBuilder#connectTimeout(Duration)`, the property `camunda.client.connectTimeout`, the environment variable `CAMUNDA_CONNECT_TIMEOUT`, and `camunda.client.connect-timeout` in the Spring Boot starter. Zero disables the limit. The timeout applies per resolved address, so with N dead addresses one request can still take N times 10 seconds. It also limits the TLS handshake that follows, which had a 3 minute limit before.
- A [follow-up](https://github.com/camunda/camunda/pull/72270) limits the value to 1 hour, because a huge value made every request fail at once (httpcore5 overflows the connect deadline, [issue](https://github.com/camunda/camunda/issues/72268)). The same overflow exists for `defaultRequestTimeout` ([issue](https://github.com/camunda/camunda/issues/72269)).
- [The gRPC connect timeout is not configurable](https://github.com/camunda/camunda/issues/71330), and gRPC job workers lose throughput for minutes during planned restarts. Whether that is the client side or the broker side is open.

Not a bug in the product, but a trap for our load tests: without a released `orchestration-tag`, the load test workflow builds the Camunda image from the branch. Brokers running main code against Elasticsearch 8.18.0 failed the schema initialization (`Failed to check existence of index ... status: 400`), because the client of main sends the compatibility header for version 9 (`compatible-with=9`). A HEAD request on the index with `compatible-with=9` returns 400, with `compatible-with=8` 404. The brokers stayed not Ready and the exporter retried more than 280 times. We used the released 8.10.11 image instead.

## Recommendations and next steps

- **Document the client connect timeout and give gRPC the same.** The REST fix is released on all affected versions. The setting still needs documenting ([docs issue](https://github.com/camunda/camunda-docs/issues/11013)), and gRPC needs a configurable connect timeout instead of Netty's fixed 30 seconds.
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

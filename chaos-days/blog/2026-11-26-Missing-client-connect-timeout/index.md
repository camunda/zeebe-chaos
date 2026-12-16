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

In our [previous chaos days on rolling restarts](https://camunda.github.io/zeebe-chaos/2026/11/24/Rolling-restarts-on-SaaS-and-SM), we observed that on Self-Managed (SM) 8.10, REST long polling was by far the worst case. The job workers stopped for about 6 minutes during a rolling restart of the brokers, and `minReadySeconds` did not help. Our hypothesis was the embedded gateway: the clients lose all their connections when the brokers restart.

![Rolling restarts of SM 8.7 and 8.10 from the previous post](sm-restart-comparison.png)

Today Jon and I tested that hypothesis step by step, with a standalone gateway, with the embedded gateway, with a ClusterIP Service, with a `preStop` sleep, and with a client fix we found along the way.

<!--truncate-->

**TL;DR;**

A rolling restart of the gateways stalled REST long-polling workers for about 6 minutes, even though every pod was Ready and `minReadySeconds` on the brokers did not help. The cause is a [missing connect timeout in the Java REST client](https://github.com/camunda/camunda/issues/71329): a connect to the address of a deleted pod waits about 127 seconds per address, and the job worker has a single poller, so it activates nothing in the meantime. A 10-second connect timeout, which is [merged](https://github.com/camunda/camunda/pull/71224) and backported to 8.8, 8.9 and 8.10, removed the stall on the standalone gateway. On the embedded gateway, the timeout alone already helped, and only the timeout together with `minReadySeconds=90` avoided the large dip.

The [results at a glance](#results-at-a-glance) show the chart of the main runs. All results are single runs per setup (the stall without the fix was seen in several runs), with different steady phases and baselines. The differences between runs are indicative.

## Chaos Experiment

The idea behind this chaos experiment was to isolate the impact of the gateway setup and the Kubernetes Service on the observed stalling of REST long-polling workers during rolling restarts. We changed the setup step by step to identify the root cause for this stall.

During our experiments, we restarted the gateways and brokers in SM 8.10 clusters under realistic load and observed what the job workers did. The load was the `realistic` scenario at about 150 job completions per second. Between the runs, we changed the gateway type, the Kubernetes Service the clients use, the brokers' `minReadySeconds`, a `preStop` sleep on the gateways, and the client code. After each restart, we measured how long the job completion rate per second remained low.

### Setup

Our load test environment consisted of the components and configurations listed below:

- **Image:** the released `camunda/camunda:8.10.11` for brokers and gateways.
- **Brokers:** 3 pods with 4 CPU and 4 GiB each (requests equal limits), on `n2-standard-8` nodes with a 64 GiB SSD volume.
- **Standalone gateways:** 3 pods with 1 CPU and 1 GiB each.
- **Secondary storage:** Elasticsearch 8.18.0. Optimize and the read benchmarks were off. Identity with Keycloak, OIDC, and authorizations enabled.
- **Workload:** the `realistic` scenario at about 150 job completions per second. Starter and worker use REST (`CAMUNDA_CLIENT_PREFER_REST_OVER_GRPC=true`). Job streaming is disabled (`CAMUNDA_CLIENT_WORKER_DEFAULTS_STREAM_ENABLED=false`), so the worker long-polls.
- **Clients:** The clients with the connect timeout were built from the branch of the [fix](https://github.com/camunda/camunda/pull/71224); the other clients are the ones without it.
- **Client DNS settings:** none. `useClientSideLoadBalancing` is not enabled, and there is no JVM DNS cache setting in the pods.

In the following sections, we describe two important aspects of our chaos experiment: the difference between embedded and standalone gateway setups, and the differences between the deployed Kubernetes Services.

#### Embedded and standalone gateway

SM differs from our SaaS setup. The Camunda Helm chart deploys the orchestration cluster as one StatefulSet, and the gateway is embedded in each broker. This is to reduce complexity, and since 8.8, we no longer have a standalone gateway deployment in the chart. A rolling restart of the brokers therefore also restarts every gateway the clients talk to.

To separate the two again, we added a standalone gateway through the supported `global.extraManifests` value: a Deployment `camunda-sgw` with 3 replicas and a Service in front of it. The brokers keep their embedded gateways, but they get no client traffic in that setup. In the [appendix](#appendix-the-standalone-gateway-manifest), the manifest is provided.

In the diagram below, we illustrate the difference between the embedded gateway setup (the chart default) and our standalone gateway test setup.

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

- **The headless Service** (`clusterIP: None`) returns the IP addresses of all pods through DNS. The client connects directly to the pods. The load tests use it because gRPC maintains one HTTP/2 connection per client, and with a single stable address, all clients in a pod tend to end up on a single gateway. With the pod addresses, the connections spread across the gateways.
- **The ClusterIP Service** has one stable address, and kube-proxy forwards each new connection to a healthy pod. It balances connections, not requests, so a gRPC client still sits on one gateway pod for the lifetime of its connection.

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

Kubernetes is eventually consistent here, and that is working as intended. When a pod is deleted, the process stops, the EndpointSlice is updated, kube-proxy rules and DNS answers follow, and clients keep whatever they resolved before. None of these steps happen at the same instant, so a client has to tolerate addresses that are already dead. For the first deleted gateway pod in one run, we took the timing from the Kubernetes audit log and the pod log:

| Event | Time after the pod delete |
| --- | --- |
| Pod delete | 0 s |
| Gateway process stopped | 1.2 s |
| EndpointSlice update removed the pod from the Service | 2.4 s |

The Service was about 1.2 seconds behind the process. That is fast, and it does not explain a minutes-long stall on its own. It does show that the gateway stops almost at once without draining, which is what a `preStop` sleep is meant to bridge. And a client that already resolved the address does not learn about the update at all.

### Expected

As our [previous experiments](https://camunda.github.io/zeebe-chaos/2026/11/24/Rolling-restarts-on-SaaS-and-SM) have shown, rolling restarts of brokers cause disruption. We expected that splitting the gateway from the broker would isolate and reduce disruption. We also expected that `minReadySeconds` on the brokers would help, as it did in SaaS, and that a different Kubernetes Service might also reduce the impact. For a gateway restart alone, we expected the clients to retry on another address, so it should only cause a short dip.

### Actual

We ran the experiment in several runs, named A to J. The table below lists them, and the [results at a glance](#results-at-a-glance) show the main runs in one chart. We guide you through our analysis step by step, and we end with the root cause.

| Run | Gateway, Service | Change under test | Broker restart, lowest sample (broker / client) | Gateway restart |
| --- | --- | --- | --- | --- |
| A | standalone, headless | brokers `minReadySeconds=90` | 39% / 89% | stall of about 6 min |
| B | standalone, headless | none | 3% / 16% | stall of about 6 min |
| C | standalone, ClusterIP | ClusterIP Service | 31% / no dip (lowest 142/s) | no stall, lowest 94% / 94% |
| D | standalone, headless | gateways with a 5 s `preStop` sleep | not run | stall of about 6 min, same as without |
| E | standalone, headless | none, socket sampling of the worker | not examined | stall of about 7 min |
| F | standalone, headless | clients with a 10 s connect timeout | 50% / 82% | dip of about 2 min, lowest 52% / 56% |
| G | embedded, headless | none | 0% / 0%, about 6.5 min at zero | part of the broker restart |
| G2 | embedded, headless | none, repeat of G with socket sampling | 0% / 0%, about 6.5 min at zero | part of the broker restart |
| H | embedded, headless | clients with a 10 s connect timeout | 5% / 7%, below 50% for about 5 minutes | part of the broker restart |
| I | embedded, headless | 10 s connect timeout and brokers `minReadySeconds=90` | 22% / 30%, no stall | part of the broker restart |
| J | embedded, headless | brokers `minReadySeconds=90` | below 50% for about 8 minutes, 0% at the lowest | part of the broker restart |

#### Broker or Gateway?

We started with the standalone gateway, so that the gateway restart is separate from the broker restart.

The broker restart without `minReadySeconds` (Run B) resulted in 3% on the broker side and 16% on the client side. Without the delay, the next pod went down as soon as the previous one was Ready, so two brokers were likely unavailable together. With `minReadySeconds=90` (Run A), each pod cost one or two samples, and the client side stayed at 89% or above.

Then we restarted the three gateways. Both runs stalled for about 6 minutes at 0 jobs per second, while all 8 pods remained Ready the whole time. Run A is no surprise: `minReadySeconds` was only set on the broker StatefulSet, so it cannot help a gateway restart. We concluded that the stall is caused by the gateway restart itself, and that the delay between brokers does not mitigate it.

#### ClusterIP Service in front of the gateways?

The cluster for Run C is identical, except for a ClusterIP Service in front of the gateways. The same gateway restart cost one 30-second sample about 6% below the baseline (lowest 94% on both sides), against 6 minutes at zero with the headless Service. kube-proxy typically forwards a new connection to a live pod, so the client only sees a single address. Our assumption was that the stall comes from the pod addresses the client resolves with the headless Service.

#### Is the gateway stopping without draining?

While observing the restarts, we noticed that the gateway stops very quickly (1.2 s) after receiving the delete signal.
We added a `preStop` sleep of 5 seconds (`lifecycle.preStop.sleep.seconds: 5`) to the gateway container, just to explore this further.

Both gateway rollouts stopped the workload for about 6 minutes (Run D): the first one with the old pods, which had no sleep, and the second one with the 5-second sleep. Sleep keeps the old pod alive for 5 seconds longer, but it doesn't help because clients still try the addresses of deleted pods once they are gone.

#### What does the client do during the stall? (Runs B and E)

At the end of the stall in Run B, the starter logged

```sh
HttpHostConnectException: Connect to http://camunda-sgw:8080 [camunda-sgw/<ip1>, camunda-sgw/<ip2>, camunda-sgw/<ip3>] failed: Connection timed out (connect failed)
```

The three addresses are the gateway pods from before the restart. These pods were deleted within about 90 seconds, and nothing answers on the address of a deleted pod, so the connect attempts hang instead of failing fast.

In another run (Run E), we read the `/proc/net/tcp` table of the worker pod every few seconds during a gateway restart:

- **Before:** about 30 established connections to the gateways, none in `SYN_SENT`.
- **Within seconds of the first gateway going away**, the worker had no established connection to any gateway, and 5 in `SYN_SENT` to a pod that had just been deleted.
- **Waves:** It moved on to the next old address, 136 to 138 seconds apart in our samples. That is a bit more than the 127 seconds that the Linux default of 6 SYN retries takes.
- **30 established connections to the new gateways**: The stall lasted close to 7 minutes.

This shifted the suspicion from the gateway to the client: it keeps trying dead addresses for minutes at a time.

#### A connect timeout in the client (Run F)

Based on the findings above, we introduced a connection timeout in the client to prevent it from hanging on dead addresses for minutes at a time.

Run F is the cluster for Run B with a client that has a 10-second connect timeout. The gateway restart no longer stalled. A dip of about 2 minutes was left, with at least 52% of the baseline on the broker side and 56% on the client side, followed by a catch-up above the baseline.

The broker restart in the same run was noisy: 50% on the broker side and 82% on the client side at worst.

#### Embedded gateway again (Runs G to J)

On the embedded gateway, the broker restart is also the gateway restart. Without the fix (Runs G and G2, the second with socket sampling), the workload sat at about 0 for 6.5 minutes, with no warnings or errors in the starter and worker logs. The worker held connections in `SYN_SENT` to old broker addresses, one old address after the other, the same pattern as in Run E. So for clients without the fix, the embedded gateway behaves like the standalone gateway behind a headless Service.

With the 10-second connect timeout but without the delay (Run H), the broker restart dropped to 5% and stayed below 50% for about 5 minutes, but not at zero. Run H started at about 170 per second with a small backlog. With `minReadySeconds=90` but without the fix (Run J), the rate stayed below 50% for about 8 minutes. With both (Run I), there was no stall, and the lowest sample was 22%.

The `minReadySeconds` flag spaces the pod restarts, but every restarted gateway leaves dead addresses behind, so a client without a connect timeout still sits in connect for minutes after the first pod. The timeout causes a dead address to fail fast, and the flag prevents the next gateway from going down before the client has recovered. Only the two together avoided the large dip in these runs.

Back to the first expectation: splitting the gateway from the broker did not isolate the disruption behind the headless Service as long as the clients had no connect timeout; the stall only moved from the broker restart to the gateway restart. Behind a ClusterIP Service (Run C), there was no stall.

### Root cause: hanging connections during rolling restarts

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
2. **The Java REST client had no connect timeout.** `HttpClientFactory` only sets a response timeout, and the response timeout starts once the connection exists. So the connect waits until the operating system gives up.
3. **Linux gives up after about 127 seconds.** In the worker pod, `tcp_syn_retries` is 6, the default (see the [tcp man page](https://man7.org/linux/man-pages/man7/tcp.7.html)). The retries back off from 1 second and double, so 1 + 2 + 4 + 8 + 16 + 32 + 64 seconds is about 127 seconds.
4. **The client tries the resolved addresses one after the other.** With 3 dead addresses, one request can hang about 6.3 minutes. The observed stalls of 6 to 7 minutes roughly match this window.
5. **The job worker has a single poller.** `JobWorkerImpl` holds one claimable job poller, released only when a poll succeeds or fails. A poll stuck in connect keeps it, so no other activation starts, and with no activation there are no completions.

The other runs fit the chain. With the ClusterIP Service, kube-proxy normally points at a live pod, so there is no stall (Run C). A `preStop` sleep keeps the old pod alive a few seconds longer but does not stop the clients from trying it after it is gone (Run D). A 10 second connect timeout makes each dead address cost 10 seconds instead of 127 (Run F).

#### Why gRPC and the starter are less affected

This part comes from reading the code:

- **gRPC has a connect timeout, the REST client had none.** grpc-netty sets no connect timeout itself, so Netty's default of 30 seconds per address applies (`DefaultChannelConfig.DEFAULT_CONNECT_TIMEOUT = 30000`). We checked this in grpc-netty 1.82.2 and netty-transport 4.2.17, not in the versions the client pins (1.85.1 and 4.2.19). The Java client does not expose the setting, see the [gRPC issue](https://github.com/camunda/camunda/issues/71330).
- **gRPC uses one connection by default.** The channel is built with `forAddress`, so one multiplexed HTTP/2 connection, and a new connection is only needed when it breaks. With `useClientSideLoadBalancing` it uses `dns:///` with `round_robin`, one subchannel per resolved address. The REST client pools up to 100 connections per route and tries the resolved addresses in the order the resolver returns them, so each replacement connection can pick a dead address. Only with `useClientSideLoadBalancing` the addresses are shuffled (`RandomizedDnsResolver`) and the connections get a time to live of 1 second.
- **The starter has many requests in flight.** It creates instances at a fixed rate, with up to `maxInFlightRequests` requests in flight. A request hangs only when its connect picks a dead address first; the others use pooled connections or live addresses. The worker has exactly one outstanding poll, so one hung connect stops all activation.
- **Job streaming:** a worker with streaming enabled was less affected in earlier tests. gRPC has a connect timeout, and the worker consumes jobs differently, pushed over a stream instead of polled.
- **gRPC is not free either.** In earlier load tests on 8.10 with embedded gateways (not part of this post, not reproduced here) we saw gRPC long polling go to 0 for about 3 minutes and job streaming drop to 17 process instances per second during a restart. We did not separate the client side from the broker side there.

### Results at a glance

The chart shows the job completions per second of nine runs, one panel each: broker side solid, client side dashed. The panel of Run G also stands for Run G2, and Run E, the repeat of B with socket sampling, is left out. The top two rows are the six runs with clients without the fix; the bottom row is the three runs with the 10-second connect timeout. Blue titles are standalone gateways; purple titles are embedded gateways.

The grey areas mark the restarts, and the dotted line is the load of about 150 jobs per second. Values above it are catch-up of jobs that piled up. The x-axis counts minutes from the start of the first restart. The chart's percentages are relative to 150 per second, so they can differ by a few points from the numbers in the table above.

![Job completions per second of nine runs, without (top two rows) and with the 10-second connect timeout (bottom row)](restart-comparison-3col.png)

The chart shows that the connect timeout fix clearly improves the job completion rate during restarts, because a dead pod address now costs 10 seconds instead of minutes. With the fix, the restart of the standalone gateways also dipped less than the restart of the embedded gateways, which restarts the brokers too. A likely reason is the rolling strategy: a Deployment can surge a new pod before it removes an old one ([Deployment](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#:~:text=Kubernetes%20doesn%27t%20count,terminating%20Pods%20expires.), [StatefulSet](https://kubernetes.io/docs/concepts/workloads/controllers/statefulset/#rolling-updates)). We did not isolate this, and without the fix both setups stalled behind the headless Service. Together with the fix, `minReadySeconds` also reduced the impact on the embedded gateway. Without the fix, it did not help (Run J).

## Found Bugs

- [The Java client REST path has no connect timeout](https://github.com/camunda/camunda/issues/71329), so one dead pod address stalls the job worker for minutes. The [fix](https://github.com/camunda/camunda/pull/71224) is merged into main and backported to [8.8](https://github.com/camunda/camunda/pull/72187), [8.9](https://github.com/camunda/camunda/pull/72188) and [8.10](https://github.com/camunda/camunda/pull/72189). It adds a connect timeout of 10 seconds by default, configurable with `CamundaClientBuilder#connectTimeout(Duration)`, the property `camunda.client.connectTimeout`, the environment variable `CAMUNDA_CONNECT_TIMEOUT`, and `camunda.client.connect-timeout` in the Spring Boot starter. Zero disables the limit. The timeout applies per resolved address, so with N dead addresses, one request can still take N times 10 seconds. It also limits the subsequent TLS handshake, which previously had a 3-minute limit.
- A [follow-up](https://github.com/camunda/camunda/pull/72270) limits the value to 1 hour, because a huge value made every request fail at once (httpcore5 overflows the connect deadline, [issue](https://github.com/camunda/camunda/issues/72268)). The same overflow exists for `defaultRequestTimeout` ([issue](https://github.com/camunda/camunda/issues/72269)).
- [The gRPC connect timeout is not configurable](https://github.com/camunda/camunda/issues/71330), and gRPC job workers lose throughput for minutes during planned restarts. Whether that is the client side or the broker side is open.

## Recommendations and next steps

- **Document the client connect timeout and give gRPC the same.** The REST fix is merged and backported to all affected versions. The setting still needs documenting ([docs issue](https://github.com/camunda/camunda-docs/issues/11013)), and gRPC needs a configurable connect timeout instead of Netty's fixed 30 seconds.
- **Set `minReadySeconds` in SM as well.** It improved the broker restart on the standalone gateway on its own (Run A against Run B), and on the embedded gateway together with the client fix (Run I). The price is a rollout of about twice the time. Related issue: see [here](https://github.com/camunda/camunda-platform-helm/issues/8047).
- **Consider a standalone gateway as an optional SM deployment**, enabled by a flag. It splits the responsibilities of gateway and broker, and a broker restart then no longer restarts the gateways the clients talk to. With the connect timeout fix, this reduced the dip in our runs; without it, both setups stalled behind the headless Service. Related issue: see [here](https://github.com/camunda/camunda-platform-helm/issues/8048).
- **Look into a `preStop` configuration for the SM gateway pods.** We rolled one out to SaaS after we found connection issues caused by deleted gateway pods during node preemption. On its own, it did not change this stall (Run D), so it complements the connect timeout; it does not replace it.

## Appendix: the standalone gateway manifest

The manifest of the standalone gateway as an extra manifest, as we deployed it in the load test, without the node selector, tolerations, and pull secret of that environment. The image uses the chart helper here, instead of the registry values of the load test, and the config volume maps the `application.yaml` key of the 8.10 chart. These two parts were not re-tested in this form. It is a headless Service `camunda-sgw` (the ClusterIP cluster removed `clusterIP: None`) and a Deployment `camunda-sgw` with 3 replicas:

```yaml
apiVersion: v1
kind: Service
metadata:
  name: camunda-sgw
  labels:
    # matched by the ServiceMonitor of the gateway, so the pods are scraped
    app: camunda-platform
    app.kubernetes.io/component: zeebe-gateway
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
  labels:
    app: camunda-sgw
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
      securityContext:
        fsGroup: 1001
        runAsNonRoot: true
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: gateway
          # same image as the brokers
          image: {{ include "camundaPlatform.imageByParams" (dict "base" .Values.global "overlay" .Values.orchestration) }}
          command: ["/usr/local/camunda/bin/gateway"]
          securityContext:
            runAsNonRoot: true
            runAsUser: 1000
            readOnlyRootFilesystem: true
          env:
            - name: LC_ALL
              value: C.UTF-8
            - name: K8S_NAME
              valueFrom: { fieldRef: { fieldPath: metadata.name } }
            # the mounted broker config builds the contact points from it: camunda-0.camunda:26502 and so on
            - name: K8S_SERVICE_NAME
              value: camunda
            - name: K8S_NAMESPACE
              valueFrom: { fieldRef: { fieldPath: metadata.namespace } }
            - name: VALUES_ORCHESTRATION_CLIENT_SECRET
              valueFrom:
                secretKeyRef:
                  name: camunda-credentials
                  key: orchestration-security-authentication-oidc-secret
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
            - name: JAVA_TOOL_OPTIONS
              value: "-XX:MaxRAMPercentage=50.0 -XX:+ExitOnOutOfMemoryError"
            - name: ZEEBE_LOG_APPENDER
              value: Stackdriver
            - name: ZEEBE_LOG_STACKDRIVER_SERVICENAME
              value: zeebe-gateway
            - name: ZEEBE_LOG_LEVEL
              value: INFO
            - name: ATOMIX_LOG_LEVEL
              value: INFO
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
            # the broker configuration (key application.yaml), mounted as application.yml
            - { name: config, mountPath: /usr/local/camunda/config/application.yml, subPath: application.yml }
            - { name: tmp, mountPath: /tmp }
            - { name: data, mountPath: /usr/local/camunda/data }
            - { name: logs, mountPath: /usr/local/camunda/logs }
      volumes:
        - name: config
          configMap:
            name: camunda-configuration
            defaultMode: 492
            items:
              - { key: application.yaml, path: application.yml }
        - { name: tmp, emptyDir: {} }
        - { name: data, emptyDir: {} }
        - { name: logs, emptyDir: {} }
```

Things to know when you copy this:

- **The gateway reuses the broker configuration.** It mounts the ConfigMap `camunda-configuration` and the secret `camunda-credentials`, which only works with the release name and `fullnameOverride` set to `camunda`.
- **Three overrides are needed.** The mounted broker `application.yaml` activates the broker profile, binds an empty node ID to an int, and builds the initial contact points from `${K8S_SERVICE_NAME}`. The gateway therefore sets `SPRING_PROFILES_ACTIVE=consolidated-auth`, `VALUES_ORCHESTRATION_NODE_ID=100` and `K8S_SERVICE_NAME=camunda`, the headless Service of the brokers. The `StandaloneGateway` main class sets the profiles `gateway,standalone` itself.
- **Legacy property warnings are cosmetic.** `ZEEBE_GATEWAY_CLUSTER_HOST` and `ZEEBE_GATEWAY_CLUSTER_MEMBERID` should be `CAMUNDA_CLUSTER_NETWORK_HOST` and `CAMUNDA_CLUSTER_GATEWAY_ID`.
- **The gateways also run the schema initialization.** It retried 6 times on start and then stopped. Whether that races with the exporter, we did not verify.
- **The rollout strategy is the default `RollingUpdate`** (`maxSurge 25%`, `maxUnavailable 25%`). For 3 replicas, one new pod comes up first, and none goes down before. A new pod was Ready after about 30 seconds.

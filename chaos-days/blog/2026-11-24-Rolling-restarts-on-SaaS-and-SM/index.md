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

In these Chaos Days, we wanted to understand the impact of rolling restarts on clients.

Job workers can run into connectivity, throughput, and backpressure problems when cluster components restart or update. Over several days (2026-11-20 to 2026-11-25), we restarted gateways and brokers on Self-Managed (SM) and SaaS clusters (8.7 and 8.10), and Elasticsearch on SaaS, under a realistic load, with up to four client variants: REST long polling, gRPC long polling, gRPC job streaming, and REST hybrid job activation (REST requests with gRPC job streaming).

**TL;DR:** We tested SM and SaaS clusters, and got divergent results. In SaaS clusters, gateway restarts had no or only a marginal impact, but rolling restarts of the brokers cut processing and requests sharply (up to 70 to 80%). SM experienced significant disruptions, especially for REST long polling workers. We identified a Kubernetes setting: `spec.minReadySeconds=90`, which helped us in SaaS. It spaced out the pod restarts and mostly softened the impact. Job streaming was less affected by such rolling restarts than long polling: gRPC streaming was the least affected on SM, and on SaaS 8.10 REST hybrid job activation and gRPC streaming were both less affected than REST long polling. On SM, REST hybrid was not clearly better than long polling. On SM 8.10, the REST long polling workers stalled for minutes, even with this new setting. This turned out to be a client bug, which we cover in a follow-up post.

<!--truncate-->

Apart from the SaaS 8.7 broker restarts, which we ran twice per setting, and the SM runs of November 20, some of which we repeated (see the first experiment), all results are single runs on shared benchmark clusters, so read them as trends, not as exact numbers.

## Setup

The experiments used the following load, client variants and setups. Not every experiment used every variant, each section names the ones it used.

- **Load:** the [`realistic` scenario](https://github.com/camunda/camunda/blob/27cc4beaa3f40a17b83c452c5c7acf4a6db12922/load-tests/setup/scenarios/load-tester-values-realistic-benchmark.yaml) (bank dispute handling, six job types). The starter creates 1 root process instance per second, and each root instance starts 50 child instances. The dashboards count the child instances as well, so they show about 51 process instances per second. The workers activate about 150 jobs per second, which is a measured value, not a setting.
- **Client variants:** REST long polling, gRPC long polling, and gRPC streaming are what the names say. "REST hybrid job activation" (short: "REST hybrid") combines both: the Java client is set to prefer REST and has job streaming enabled, so it receives the jobs over a gRPC stream and uses REST for the other requests, such as completing the jobs.
- **SM:** clusters with 3 brokers and 3 partitions, 8.7 with a standalone gateway (two replicas) and 8.10 with an embedded gateway. The clients connect directly to the Kubernetes Service, with no ingress. The setups are the load test setups [`stable-87`](https://github.com/camunda/camunda/tree/27cc4beaa3f40a17b83c452c5c7acf4a6db12922/load-tests/setup/stable-87) and [`stable-810`](https://github.com/camunda/camunda/tree/27cc4beaa3f40a17b83c452c5c7acf4a6db12922/load-tests/setup/stable-810), which use the Helm chart defaults for the Services. The six SM clusters of the November 25 runs used Elasticsearch as secondary storage, 8.7 on the release 8.7.46 and 8.10 on a build of `stable/8.10` from that day.
- **SaaS:** cluster A with 8.10 and cluster B with 8.7, both G3-M. SaaS runs the gateways as a separate Deployment.

## Method

We used `kubectl rollout restart` for the gateways, the broker StatefulSet, and Elasticsearch, and `kubectl delete pod` for forced gateway restarts.

:::note
A rolling restart of a gateway Deployment [creates a new pod before it deletes an old one](https://kubernetes.io/docs/concepts/workloads/controllers/deployment/#rolling-update-deployment), so there is always a ready gateway. With an embedded gateway, a broker restart is also a gateway restart.
:::

## Chaos Experiment: SM, REST long polling, gRPC long polling and gRPC streaming (2026-11-20)

We started on Self-Managed to see how a rolling restart of the brokers and gateways affects workers on three of the client variants.

### Expected

Rolling restarts of brokers and gateways cost some throughput, but only for a short time. We did not expect a big difference between the client setups.

### Actual

We ran six clusters, 8.7 and 8.10, each with workers on REST long polling, gRPC long polling, or gRPC streaming. Every cluster had 15 minutes of steady state, then a rolling restart of the brokers (on 8.10 this includes the gateways), then 10 minutes of recovery, and on 8.7 additionally a rolling restart of the standalone gateway.

The workers in this run were built from `main`, so they used a newer client than the servers. We repeated the REST runs later with matching clients, which we cover in the follow-up post.

**8.10, embedded gateway restart.** All three setups dropped. gRPC streaming and gRPC long polling were back at the steady state after 3 to 4 minutes. REST long polling had no process instance completions (PI/s) for about 7 minutes, up to 13 requests per second were dropped, and the catch-up took until about 8 minutes after the start.

![8.10 restart of the brokers with REST long polling, gRPC long polling and gRPC streaming](sm-810-restart.png)

**8.7, brokers restart.** All three setups dipped and recovered within a few minutes. gRPC long polling kept fluctuating in the first run, which did not repeat.

![8.7 restart of the brokers with REST long polling, gRPC long polling and gRPC streaming](sm-87-broker-restart.png)

**8.7, gateway restart.** With gRPC streaming, the gateway restart was invisible in the processing metrics. gRPC long polling stayed noisy. With REST long polling, the process instance completions (PI/s) went to 0 for about 3 minutes and took about 8 minutes to recover.

![8.7 restart of the gateways with REST long polling, gRPC long polling and gRPC streaming](sm-87-gateway-restart.png)

We looked for the cause of the REST stalls. Our first hypothesis was that the REST client keeps a long poll request pinned to a dead gateway. A 1-second long poll timeout did not shorten the outage, so this alone was not it. As a cross-check, we ran k6 with 50 virtual users doing job activations with a 10-second long poll. On 8.7, k6 saw almost no errors. On 8.10, k6 also lost about 3 minutes of successful requests, with timeouts and refused connections, so on 8.10 the REST endpoint was unreachable for other clients too. The k6 requests on 8.10 timed out after 20 seconds, while the Java workers waited much longer.

![8.10 restart of the brokers, k6 job activation and the normal workload](sm-810-k6-activation.png)

### Result

The restarts are not free, even with a healthy three-broker cluster. gRPC streaming recovered fastest and cleanest, and REST long polling was the worst setup on both versions, with a multi-minute outage when the gateway restarts. On 8.10, the outage was longer, and our hypothesis at that time was the embedded gateway, since the entry point restarts together with the broker. We had no full explanation yet, and we also saw dips in the other setups after every broker restart.

Our SM test setup differs from SaaS: it has no ingress, and 8.10 embeds the gateway, so its restart coincides with the broker restart. The impact of restarts can therefore vary, which is why we wanted to run the same experiments on SaaS.

## Chaos Experiment: SaaS 8.10, gateway and broker restarts (2026-11-23)

We restarted the gateways and the brokers of the SaaS 8.10 cluster, with REST long polling workers.

### Expected

Based on our previous observations, restarting a gateway, rolling or forced, should have an observable impact. A rolling restart of the brokers causes a short dip while the partition leaders move as well.

### Actual

**Gateway.** We performed a rolling restart of the gateways, deleted single pods (`--grace-period=1`, `--now`), and deleted both pods at once. The clients lost little: a small dip, a longer availability check, and slightly more backpressure at most.

![Restart of all gateway pods](gateway-restart-all-pods.png)

**Brokers.** We ran `kubectl rollout restart statefulset zeebe`. The leadership moved between the brokers, processing and request handling went down, and the job activation and handling of the workers dropped from about 140 to about 60 per second. The clients logged many more warnings than for the gateway restarts, mostly deadline exceeded. We think a broker without a leader for a partition sends no response.

![Broker rolling restart, cluster overview](exp4-brokers-restart-overview.png)

### Result

The gateway restarts were harmless; this was different from our SM results. The broker restart was not a short dip: it cut the activations by more than half. The results are in contrast to our previous observations on rolling restarts.

## The idea: `spec.minReadySeconds`

We were discussing the results and realized that the dip during broker restarts could be mitigated by ensuring that each broker has enough time to become fully ready before the next one is restarted. This led us to consider the `spec.minReadySeconds` field in the StatefulSet.

To explain this a little: a StatefulSet replaces its pods one by one and continues as soon as the new pod is ready. For a broker, this is too early: ready does not mean that the leadership has moved back and the cluster has settled, so the next broker goes down while the cluster is still shaky.

`spec.minReadySeconds` changes this. The StatefulSet waits until a new pod has been ready for the given time before it replaces the next pod. The field is not part of the pod template, so setting it does not restart anything, and the next rollout uses it. See the [Kubernetes documentation](https://kubernetes.io/docs/concepts/workloads/controllers/statefulset/#minimum-ready-seconds). We used 90 seconds. The price is that the rollout takes longer, and during version updates you could run a mixed set of versions.

## Chaos Experiment: SaaS 8.7, broker restarts with and without `minReadySeconds` (2026-11-24)

To test the `minReadySeconds` idea, we restarted the brokers of the SaaS 8.7 cluster with and without it.

### Expected

We expected that 8.7 would behave similarly to 8.10, with the broker restarts causing a noticeable dip in processing and requests, but that setting `minReadySeconds` would mitigate this impact.

### Actual

With REST long polling workers, we restarted the brokers four times, twice without and twice with `minReadySeconds=90`, and restarted the gateways once.

**Without the setting**, processing and requests dropped by about 70 to 80%, backpressure spiked to 80 to 90%, and our test SLO was missed (reaching 150 jobs per second). The impact was similar in both runs.

![Broker rolling restart without minReadySeconds](day2-rollout-restart-broker-overview.png)

**With the setting**, the first run showed only smaller dips in throughput and no significant backpressure. The second run had an impact of about 10 to 20% on processing and requests and slightly more backpressure. The rollouts took clearly longer.

![Broker rolling restarts on SaaS 8.7, the two runs without and the two with minReadySeconds](day2-2-run-min-ready-overview.png)

![Broker rollout on SaaS 8.7, the two runs without and the first run with minReadySeconds](day2-min-ready-rollout.png)

The clients logged many errors. Without the setting, mostly `429` errors and request limit exhaustion. With the setting, they still logged `500` and `503` errors that look serious, although the error rate was much lower. Our client metrics showed none of them.

**The gateway** rolling restart on 8.7 had no measurable impact.

### Result

`minReadySeconds=90` clearly softened the broker restart on 8.7, as expected, from a drop of 70 to 80% to a drop of at most 10 to 20%. The gateway restart was harmless again.

## Chaos Experiment: SaaS, Elasticsearch rolling restarts (2026-11-24)

Updates also roll Elasticsearch, so we checked whether the clients noticed it.

### Expected

Elasticsearch has no role in the request path of the clients, so a rolling restart should not affect them as long as the exporters can catch up.

### Actual

We restarted Elasticsearch on the 8.7 and 8.10 clusters. The clients did not notice it, apart from a short spike in exporting and 1 to 2% more backpressure. The rollout took much longer than the plain Zeebe rollouts.

![Elasticsearch rolling restart, cluster overview](day2-es-restart-overview.png)

### Result

No meaningful impact on the clients. We think the impact depends on how long Elasticsearch is unavailable. This holds for a constant load without overload and backlog.

## Chaos Experiment: SaaS 8.10, protocols with and without `minReadySeconds` (2026-11-25)

To see whether the client protocol changes the effect of `minReadySeconds`, we ran the broker restart with different workers on the SaaS 8.10 cluster. We did not test this on the 8.7 cluster, as the earlier SaaS runs showed a similar impact on both versions, and the deployments are the same in SaaS.

### Expected

gRPC streaming had looked less affected by restarts in the SM experiments, so we expected streaming (REST hybrid and gRPC streaming) to be less affected than long polling, and `minReadySeconds` to reduce the dip in each setup.

### Actual

We repeated the broker restart on cluster A (8.10) with three worker setups, each without and with `minReadySeconds=90`.

- **REST hybrid:** the activations of the most affected worker dropped by about 30% without the setting and by about 5% with it.
- **gRPC streaming:** a bigger drop without the setting than with it, where it was only a slight dip. Even without it, the impact stayed marginal compared to REST long polling.
- **REST long polling:** the biggest drop of all runs and instability afterward. The run with the setting looked better.

![REST hybrid rolling restart, without and with minReadySeconds](day3-rest-push-rolling-restart-min-ready.png)

![gRPC streaming rolling restart, without and with minReadySeconds](day3-grpc-switch-restart-without-overview.png)

![REST long polling rolling restart, without and with minReadySeconds](day3-rest-poll-min-rdy-restart.png)

Before these runs, the cluster had used REST long polling. Switching to REST hybrid raised the throughput by 12 to 18%, as the cluster completed the process instances it had accumulated. Switching back to long polling dropped it right away.

### Result

In these single runs, REST hybrid and gRPC streaming were less affected than long polling, and `minReadySeconds` reduced the dip for both. For long polling, the run with the setting looked better, but the instability afterward makes this a single, unconfirmed observation.

## Chaos Experiment: six SM clusters, broker restarts with and without `minReadySeconds` (2026-11-25)

To find out whether the SaaS findings hold on Self-Managed, we repeated the broker restart there.

### Expected

On SM we expected the same trends as on SaaS: the broker restart hurts, `minReadySeconds` softens it, and streaming is less affected than long polling.

### Actual

We restarted the brokers of six SM clusters (8.7 and 8.10, each with REST long polling, REST hybrid, and gRPC streaming) in the same minute, first without `minReadySeconds`, then with `minReadySeconds=90`, and measured the completed jobs per second on the broker side. The protocol and the streaming mode were verified from the broker metrics before the restart.

![SM 8.7 clusters, overview of the restarts](sm-87-overview.png)

![SM 8.10 clusters, overview of the restarts](sm-810-overview.png)

![Job completions per second of the six clusters during the broker restart, without (grey) and with minReadySeconds=90 (blue)](sm-restart-comparison.png)

The chart shows, for each cluster, how far the job completions fall below the normal rate (the dotted line, about 150 jobs per second, and about 96 for 8.7 REST hybrid) and for how long, without and with `minReadySeconds`. The dashed line marks the start of the restart, and values above the dotted line are the catch-up of jobs that piled up. The values are the broker-side job completions per second from Prometheus, taken once per minute. The x-axis counts minutes from the start of the restart.

| Cluster | Round 1, no `minReadySeconds` | Round 2, `minReadySeconds=90` |
| --- | --- | --- |
| 8.7 gRPC streaming | smallest impact of all, 2 minutes | three dips of about 1 minute, deeper than in round 1 |
| 8.7 REST long poll | one dip with 0 jobs for a minute, 3 minutes | three dips of about 1 minute |
| 8.7 REST hybrid | 3 minutes | three dips of about 1 minute |
| 8.10 gRPC streaming | 3 minutes | short separate dips |
| 8.10 REST hybrid | 4 minutes, catch-up 10 minutes | dips for about 8 minutes, then catch-up |
| 8.10 REST long poll | **no completion for 6 minutes** | **no improvement, 0 to 36 jobs per second for 7 minutes** |

### Result

- **`minReadySeconds=90` spaces the pod restarts.** On 8.7 and on 8.10, gRPC streaming's single dip of 2 to 3 minutes became shorter dips of about 1 minute, spaced by the pod restarts (on 8.7 the dips were deeper than in round 1). The rollout takes longer, about 4 minutes on 8.7 and 5.5 minutes on 8.10 between the first and the last pod.
- **gRPC streaming had the smallest impact on both versions,** even though its 8.7 dips were deeper with the setting.
- **8.10 REST had a multi-minute impact in both rounds** (long polling in round 2 also had a broker pod eviction, see the caveats). With long polling, the workers activated no job for 6 minutes, although two of three brokers were up. With REST hybrid, the brokers kept completing, but the worker could not observe many of its completions: in round 1 the queue of pending completion requests overflowed and about 16k completion trackings were dropped (worker metric), meaning we do not know the outcome of those requests. In the same round, the brokers timed out about 11.6k jobs, which is the most of the three 8.10 clusters (gRPC streaming about 0.8k, REST long polling about 24).

_Caveats:_

- One run per cluster and round, all six on a shared benchmark cluster. Two unrelated pod evictions disturbed one gateway (8.7, round 1) and one broker (8.10 REST long poll, round 2).
- The 8.7 REST hybrid baseline was degraded: it completed about 96 instead of 153 jobs per second, and its backlog grew. The depth for this cluster is relative to that baseline.
- For 8.10 REST hybrid in round 2, the brokers timed out about 21k jobs, and the worker dropped about 3k completion trackings. These count different events (a broker job timeout versus a full completion queue on the worker), so we report them separately.

For broker restarts, SM 8.7 resembles SaaS: both have a standalone gateway, REST has the larger impact, and gRPC streaming performs best. `minReadySeconds` spreads the impact into shorter dips on SM, but unlike on SaaS it did not make them shallower.

SM 8.10 is worse, and `minReadySeconds` clearly helped only with gRPC streaming. Our hypothesis at that time was the embedded gateway, which takes the client connections down with each broker.

## Found bugs

We discussed the results internally, which led to an [epic](https://github.com/camunda/camunda/issues/70706) to mitigate the impact of rolling restarts in general.

Later, the stall of SM 8.10 with REST long polling turned out to be a client bug: the Java REST client had no connect timeout. As k6 saw, the endpoint was unreachable for a while, and without the timeout, the Java workers waited much longer than k6. See the follow-up post [Missing client connect timeout](https://camunda.github.io/zeebe-chaos/2026/11/26/Missing-client-connect-timeout).

In addition, we recommended the use of `spec.minReadySeconds` on the broker StatefulSets to reduce the impact of rolling updates. See the [Helm chart issue](https://github.com/camunda/camunda-platform-helm/issues/8047) for example.

### Client observability

Many problems were visible only in the client logs:

- The 8.7 clients logged `429` request limit and `500` and `503` errors, but our client metrics showed none of them, because neither the client SDK nor the 8.7 load tester exposes them. See the [issue about observability in the clients](https://github.com/camunda/camunda/issues/64528).
- Clients with long polling log warnings, for example about backpressure, regularly. This noise makes it hard to see which errors matter.
- The 8.10 load tester has worker metrics (completions and message publications by outcome, pending and dropped completion tracking). They showed the overflow on 8.10 REST hybrid, which the broker metrics do not show.

## Next steps and recommendations

- Set `spec.minReadySeconds` on the broker StatefulSets to reduce the impact of a rolling update. On SM 8.10, it clearly helped only gRPC streaming workers. We roll it out in SaaS and look into whether it can apply to version updates as well. 90 seconds is a starting point that can likely be tuned.
- Use job streaming instead of long polling where possible. gRPC streaming was disrupted the least on SM, and on SaaS 8.10 REST hybrid and gRPC streaming were both less affected than long polling. On SM, REST hybrid was not clearly better than long polling. See also the [previous post](https://camunda.github.io/zeebe-chaos/2026/11/19/Idle-workers-and-job-polling-load).
- Reduce the impact of broker restarts and leadership changes, including the time leader changes and broker bootstraps take. This is where we pay the actual price; see the [issue about leader elections during planned broker restarts](https://github.com/camunda/camunda/issues/70758).
- Make the client errors clearer and improve the observability of the clients ([issue](https://github.com/camunda/camunda/issues/64528)). The errors look serious but may not be that problematic.
- Check whether a standalone gateway with 8.10 changes the result.
- Check whether an ingress in front of the SM cluster changes the result.
- Work out a recommendation for SM users on rolling restarts.

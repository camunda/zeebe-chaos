---
layout: posts
title:  "Identical clusters, different results: the n2 CPU lottery"
date:   2026-11-19
categories:
  - chaos_experiment
tags:
  - performance
  - reliability
authors:
  - zell
---

# Chaos Day Summary

We had seen a pattern in our daily load tests several times, and not only recently: the same test, on the same build, with the same configuration, sometimes ran clean and sometimes got stuck at 40 to 50% rejected requests. It was most visible in the variant without secondary storage ("None"), because that variant is more sensitive to the CPU performance of the broker and does not depend on the performance of Elasticsearch. In November 2026 we investigated it as an incident (tracked in [camunda/camunda#68316](https://github.com/camunda/camunda/issues/68316)). Several things contributed. This chaos day tells the story of one of them, because it can affect other workloads too: **fresh GKE `n2` nodes can come in a fast and a slow class**.

**TL;DR;** Fresh GKE `n2` nodes without a minimum CPU platform (we measured `n2-standard-4` and `n2-standard-8` in zones b, c and d of `europe-west1`) come in a fast and a slow class that report the same CPU model, flags, platform, and no steal time. The slow class reaches roughly 37% of the speed in a `sysbench` CPU benchmark, and without a minimum platform you cannot choose which class you get, while the share of slow nodes differs by zone. Pinning the pool to Ice Lake with `min_cpu_platform` removed the slow class in every probe we ran.

<!--truncate-->

## Chaos Experiment

We did not inject a fault here. The "experiment" was a systematic comparison: identical clusters, identical build, then differences in the cluster, the pods, and the nodes.

### Expected

Identical clusters should deliver identical throughput within a few percent at max 5-10% deviation. A cluster that sits at 40 to 50% rejected requests should have an event in its window, such as a restart or a leader change, or a configuration difference.

### Actual

#### What we saw

The daily load test without secondary storage ran the same build and configuration every day. On a good day (2026-10-30) it rejected 0.4% of the requests and processed about 5000 records per second. On the bad days it rejected 51% (2026-11-03), 47% (2026-11-04) and 39% (2026-11-05), at about 3600 to 4000 records per second. In the last five weekdays we queried, four were bad. Nothing in the test had changed, so the question was what differed between the runs.

#### How we investigated: ruling things out, cheapest first

We worked through the same order every time, and it is worth keeping:

1. **Cluster level.** Backpressure (dropped requests against received requests), CPU throttling per broker, processing latency. A pod that runs at its CPU limit is throttled and then looks like slow code.
2. **Events in the window.** Pod replacement, restart, leader change. After a failover one broker carries extra partitions and saturates, so the window is disturbed even though the hosts are fine.
3. **Configuration.** The Helm values, node pool labels, and image tag against a good cluster.
4. **Per broker.** In five clusters with 3 partitions each (15 in total), the 4 partitions led by the slowest broker rejected about 50% of their requests, and the 10 partitions led by the other brokers about 22%. The 15th partition changed leaders between the two and is in neither group.
5. **The host.** CPU model, clock, a CPU benchmark, steal time.

The first four steps explained some runs, but not all of them. The slow broker had no event and a normal configuration, so we looked at the node.

#### What we found: two classes of the same machine

A single-thread `sysbench` run on the broker nodes of four test clusters on 2026-11-04 showed 2 of 10 nodes about 65% slower than the rest, and they were still that slow an hour later. The cluster with two of its three brokers on those nodes was the slowest one. On the bad daily run of 2026-11-05, two of the three brokers sat on nodes about four times slower than the third (benchmarked while loaded, so only the relation between the brokers counts). Disk fsync latency was the same on all three, so the disk did not separate them. That pointed at the nodes themselves.

To rule out our own load, we ran `sysbench` on fresh, idle `n2-standard-4` nodes and found two distinct classes. The slow class also showed up on nearly idle on-demand nodes of our stable pool, so it is not specific to Spot. The table shows the 12 fresh nodes we checked in detail.

We ran a one-thread CPU benchmark in an `alpine:3.20` pod on each node (`apk add sysbench`, zones of `europe-west1`):

```bash
sysbench cpu --threads=1 --time=15 run | grep 'events per second'
```

The result is in `sysbench` events per second, not Zeebe events. Compare nodes of the same machine type, and run it more than once, because the noise between runs on one node is noticeable.

| | Fast class | Slow class |
|---|---|---|
| `sysbench` CPU events per second | 2568 to 2599 | 967 to 975 |
| `cpu MHz` in `/proc/cpuinfo` | exactly 2799.998 | 2800.204 to 2800.250 |
| CPU model and flags in the guest | identical | identical |
| CPU platform reported by GCE | `Intel Cascade Lake` | `Intel Cascade Lake` |
| Steal time | 0 | 0 |

The slow class reached about 37% of the fast one in the `sysbench` CPU benchmark and about 70% in the memory benchmark. A `stress-ng` CPU run showed no difference, so the effect depends on the instruction mix and the benchmark you pick matters.

Two things stand out:

- **Steal time stays 0.** A clean steal does not clear a host. The hypervisor does not report the difference.
- **The only visible hint is the clock value.** The slow nodes report a `cpu MHz` that is slightly above 2800, while the fast ones report exactly 2799.998. That is a cheap detector for fresh `n2` nodes:

```bash
grep -m1 'cpu MHz' /proc/cpuinfo
```

On the 12 fresh nodes we checked in detail, 5 were fast and 7 were slow. A scan of 57 brokers in our running clusters found 44% (25 brokers) with the slow-class `cpu MHz` value. They processed about 30% fewer records per CPU-second (median 276 against 396), measured in one snapshot across different workloads. The share of slow nodes differed by zone and over time. These are fresh, idle nodes from the first days of the investigation (2026-11-04 and 2026-11-05):

| Zone | `n2-standard-4` slow | `n2-standard-8` slow |
|---|---|---|
| b | 0 of 9, 45 minutes later 5 of 10 | 0 of 5 |
| c | 0 of 10 | 0 of 6 |
| d | 6 of 10 | 5 of 6 |

It is not a node count effect, since zone c has the most nodes, and it is not specific to small nodes.

This explains why the same daily test was good on some days and bad on others. Our load test picks the zone of a cluster by hash, `md5(namespace) mod 3`, and the daily namespace contains the date, so the date decided the zone. The daily None-gRPC runs in zone d were bad on every known day (2026-10-20, 2026-11-02, 2026-11-04 twice and 2026-11-05), while zones b and c were mostly good. Pinning five clusters to zone c, which had looked clean, did not help: 0 of 5 recovered, and 4 of 5 had a slow node. An AMD `c3d` pool showed no slow class in 6 nodes.

![Sysbench results of fast and slow nodes](sysbench-classes.svg)

The figure shows two earlier probes with 23 fresh nodes, 14 fast and 9 slow, one dot per node. It is not the same set as the table, so the ranges differ slightly, but it shows the same two classes.

#### Does the slow host explain the stuck state?

In our data, yes, through capacity:

- **The stuck state is load-sustained.** Halving the starter rate on a stuck cluster cleared it in about 4 minutes, and restoring 500 process instances per second tipped it back in about 4 minutes. This is consistent with 500 per second being above what a cluster with a slow broker can handle. We did not show real hysteresis.
- **The host class separated the clusters.** Of 8 scored clusters, all with only fast nodes recovered, and all with one or two slow nodes were stuck or partly stuck.
- **Slow brokers do less per CPU-second.** Under load they processed about 370 records per CPU-second against about 580, with higher flush latency and more throttling. Across 17 None-gRPC runs, the rejected share correlated with the median records per CPU-second at Spearman -0.84.

#### Why does this happen?

The [Google documentation](https://docs.cloud.google.com/compute/docs/general-purpose-machines#n2_series) lists two CPU platforms for `n2`: Cascade Lake and Ice Lake. By default Cascade Lake is used up to 80 vCPUs. We asked Google, and they confirmed that without `min_cpu_platform` the setting stays `AUTOMATIC`, which gives Cascade Lake if it is available in the zone, and that a random assignment of CPU families is normal. They also said that different vCPU families can perform differently. Google's answer covers the platform assignment. Why two performance classes both report Cascade Lake is not explained, and we did not find out. Which class a node gets looks random to us. What we know is that pinning Ice Lake removed the slow class in every probe.

With `min_cpu_platform` set to Ice Lake, all 14 probes of a test pool were in the fast class. The `cpu MHz` reads about 2600.0, nothing like the other values, the platform is reported as Ice Lake, and `sysbench` reached 2502 to 2613 events per second, close to the fast Cascade Lake nodes.

We pinned all our `n2` node pools to Ice Lake on 2026-11-10. On 2026-11-13, a `sysbench` run on the 138 live nodes (`n2-standard-4` and `n2-standard-8`, next to running brokers) found none near the slow class of about 980 events per second.

Note that the `cpu MHz` detector is specific to Cascade Lake pools. On an Ice Lake pool, the value is about 2600 and the check does not separate classes.

#### What we could not explain

After the pin, one cluster was still about 10% less efficient per CPU-second with 28% CPU throttling, with no event in its window and a normal CPU model, steal and heap. Its nodes were gone when we checked, so we could not run a node benchmark. In another verification cluster, a single broker was slow for hours and recovered on its own. It was a single sample each time and we could not prove a cause. Our best guess is noisy neighbors, which is suspected but not proven. The evidence is gone unless it is captured during the phase, so if it shows up again, capture a node benchmark, steal, and CPU pressure right then.

## Results at a glance

Identical clusters are only identical if the hosts are. A fresh GKE `n2` node can be fast or slow with the same CPU model, flags, and platform reported. It is one of several independent causes behind our stuck daily runs. The others were in our own test setup (too few worker threads, brokers throttled at 3 CPU with too little headroom, a write rate limit) and in a daily test that mixed regression and maximum-load purposes, as described in the [closing update of the incident](https://github.com/camunda/camunda/issues/68316#issuecomment-6857830554). The slow hosts show most without secondary storage. gRPC with Elasticsearch shows the same zone pattern (zone d: about 33% fewer records per CPU-second), but it is rejected at 45 to 58% in every zone because of exporter backpressure, and the REST variants show no clear zone effect.

We only measured `n2-standard-4` and `n2-standard-8` in one region, and the effect depends on the workload. But a workload that behaves like the `sysbench` test on a GKE `n2` node pool without `min_cpu_platform` can land on the slow class and see the same unexplained difference between identical deployments.

## Recommendations and next steps

- Set `min_cpu_platform` to Ice Lake for `n2` pools (a minimum of Cascade Lake still allows the slow class), or benchmark a sample of fresh nodes before you trust numbers from a new pool, zone, or machine type.
- Plan for the cost of pinning: GKE re-creates the node pool to apply it. Google also points out that a minimum platform reduces the pool of available hardware, so capacity in a zone can be lower.
- Consider newer machine families. For CPU-bound workloads Google recommends Gen4 VMs: the N4 variants (`n4`, `n4d`, `n4a`), or the C4 variants (`c4`, `c4d`, `c4a`) for better performance. In their tests N4 gave a better cost to performance ratio than N2. Gen4 VMs need Hyperdisk instead of the older SSD persistent disks. We did not test them yet.
- Check the cheap things first when identical clusters differ: backpressure, throttling, events, configuration, then the host.

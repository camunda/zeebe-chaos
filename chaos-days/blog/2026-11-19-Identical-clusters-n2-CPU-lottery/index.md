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

We had seen a pattern in our daily load tests several times, and not only recently: the same test, on the same build, with the same configuration, sometimes ran clean and sometimes got stuck at 40 to 50% rejected requests. It was most visible in the variant without secondary storage ("None"), because that variant is more sensitive to the CPU performance of the broker and does not depend on the performance of Elasticsearch. In November 2026 we investigated it as an incident (tracked in [camunda/camunda#68316](https://github.com/camunda/camunda/issues/68316)). Several things contributed. This chaos day tells the story of one of them, because it can affect other workloads too.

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
4. **Per broker.** In five clusters with 3 partitions each, the 4 partitions led by the slowest broker rejected about 50% of their requests, and the 10 partitions led by the other brokers about 22%. The 15th partition changed leaders and is in neither group.
5. **The host.** CPU model, clock, a CPU benchmark, steal time.

The first four steps explained some runs, but not all of them. The slow broker had no event and a normal configuration, so we looked at the node.

#### What we found: two classes of the same machine

We benchmarked the CPU of the broker nodes, in some test clusters and in a bad daily run. In both, some brokers sat on nodes that were several times slower than their neighbors, and they were still that slow an hour later. The slowest cluster had two of its three brokers on such nodes. The brokers ran the same code and configuration but showed different CPU throttling, so the code was not the difference. That left the node, the usage, or the virtualization. Disk latency was the same everywhere, so the difference sat in the CPU of the nodes.

To rule out our own load, we ran a one-thread CPU benchmark in an `alpine:3.20` pod (`apk add sysbench`) on fresh, idle `n2-standard-4` nodes in `europe-west1` and found two distinct classes. The slow class also showed up on nearly idle on-demand nodes of our stable pool, so it is not specific to Spot. The table shows 12 of these nodes in detail, 5 fast and 7 slow.

```bash
sysbench cpu --threads=1 --time=15 run | grep 'events per second'
```

The result is in `sysbench` events per second, not Zeebe events. We compared only nodes of the same machine type and ran it several times per node, because the noise between runs on one node is noticeable.

| | Fast class | Slow class |
|---|---|---|
| `sysbench` CPU events per second | 2568 to 2599 | 967 to 975 |
| `cpu MHz` in `/proc/cpuinfo` | exactly 2799.998 | 2800.204 to 2800.250 |
| CPU model and flags in the guest | identical | identical |
| CPU platform reported by GCE | `Intel Cascade Lake` | `Intel Cascade Lake` |
| Steal time | 0 | 0 |

The slow class reached about 37% of the fast one in the `sysbench` CPU benchmark and about 70% in the memory benchmark. A `stress-ng` CPU run showed no difference, so the effect depends on the instruction mix and the benchmark you pick matters.

Steal time stays 0, so a clean steal does not clear a host: the hypervisor does not report the difference. The only visible hint is the clock value, slightly above 2800 on slow nodes and exactly 2799.998 on fast ones. That is a cheap detector for fresh `n2` nodes:

```bash
grep -m1 'cpu MHz' /proc/cpuinfo
```

A scan of 57 brokers in our running clusters found 44% (25 brokers) with the slow-class `cpu MHz` value. The share of slow nodes differed by zone and over time. The next table counts the slow nodes among the fresh, idle nodes we benchmarked per zone and machine type on 2026-11-04 and 2026-11-05:

| Zone | `n2-standard-4` slow | `n2-standard-8` slow |
|---|---|---|
| b | 0 of 9, 45 minutes later 5 of 10 | 0 of 5 |
| c | 0 of 10 | 0 of 6 |
| d | 6 of 10 | 5 of 6 |

It is not a node count effect, since zone c has the most nodes, and it is not specific to small nodes.

This explains why the same daily test was good on some days and bad on others. Our load test picks the zone of a cluster by hash, `md5(namespace) mod 3`, and the daily namespace contains the date, so the date decided the zone. The daily None-gRPC runs in zone d were bad on every known day (2026-10-20, 2026-11-02, 2026-11-04 twice and 2026-11-05), while zones b and c were mostly good. Pinning five clusters to zone c, which had looked clean, did not help: 0 of 5 recovered, and 4 of 5 had a slow node. An AMD `c3d` pool showed no slow class in 6 nodes.

![Sysbench results of fast and slow nodes](sysbench-classes.svg)

The figure shows 23 fresh nodes from two earlier probes (14 fast, 9 slow), one dot per node. It is a different set than the table, with slightly different ranges and the same two classes.

#### Does the slow host explain the stuck state?

In our data, yes, through capacity:

- **The stuck state is load-sustained.** Halving the starter rate on a stuck cluster cleared it in about 4 minutes, and restoring 500 process instances per second tipped it back in about 4 minutes. This is consistent with 500 per second being above what a cluster with a slow broker can handle. We did not show real hysteresis.
- **The host class separated the clusters.** Of 8 scored clusters, all with only fast nodes recovered, and all with one or two slow nodes were stuck or partly stuck.
- **Slow brokers do less per CPU-second.** Under load they processed about 370 records per CPU-second against about 580, with higher flush latency and more throttling. Across 17 None-gRPC runs, the rejected share correlated with the median records per CPU-second at Spearman -0.84.

#### Why does this happen?

The [Google documentation](https://docs.cloud.google.com/compute/docs/general-purpose-machines#n2_series) lists two CPU platforms for `n2`: Cascade Lake and Ice Lake. By default Cascade Lake is used up to 80 vCPUs. We asked Google, and they confirmed that without `min_cpu_platform` the setting stays `AUTOMATIC`, which gives Cascade Lake if it is available in the zone, and that a random assignment of CPU families is normal. They also said that different vCPU families can perform differently. Google's answer covers the platform assignment. Why two performance classes both report Cascade Lake is not explained, and we did not find out. Which class a node gets looks random to us.

With `min_cpu_platform` set to Ice Lake, all 14 probes of a test pool were in the fast class. The `cpu MHz` reads about 2600.0, nothing like the other values, the platform is reported as Ice Lake, and `sysbench` reached 2502 to 2613 events per second, close to the fast Cascade Lake nodes.

Public sources describe Ice Lake as the faster generation. [Google's announcement of Ice Lake for N2](https://cloud.google.com/blog/products/compute/compute-engine-n2-vms-now-available-with-intel-ice-lake) names larger mid-level and last-level caches and higher memory bandwidth, and reports 30% or better price-performance than the previous N2 generation. The [Tom's Hardware review of the Ice Lake server chips](https://www.tomshardware.com/news/intel-ice-lake-xeon-platinum-8380-review-10nm-debuts-for-the-data-center) cites Intel's up to 20% IPC uplift from the new core on a denser 10nm process, with lower peak clocks than Cascade Lake. That does not explain our finding. The differences in those sources are far smaller than the 2.7x between our two classes, and in our probes Ice Lake matched the fast Cascade Lake class and did not beat it.

We pinned all our `n2` node pools to Ice Lake on 2026-11-10. On 2026-11-13, a `sysbench` run on the 138 live nodes (`n2-standard-4` and `n2-standard-8`, next to running brokers) found none near the slow class of about 980 events per second.

Note that the `cpu MHz` detector is specific to Cascade Lake pools. On an Ice Lake pool, the value is about 2600 and the check does not separate classes.

#### What we could not explain

After the pin, one cluster was still about 10% less efficient per CPU-second with 28% CPU throttling, with no event in its window and a normal CPU model, steal and heap. Its nodes were gone when we checked, so we could not run a node benchmark. In another verification cluster, a single broker was slow for hours and recovered on its own. It was a single sample each time and we could not prove a cause. Noisy neighbors are suspected but not proven. If it shows up again, capture a node benchmark, steal, and CPU pressure during the phase, because the evidence is gone afterwards.

## Results at a glance

Identical clusters are only identical if the hosts are. The slow `n2` class is one of several independent causes behind our stuck daily runs. The others were in our own test setup (too few worker threads, brokers throttled at 3 CPU with too little headroom, a write rate limit) and in a daily test that mixed regression and maximum-load purposes, as described in the [closing update of the incident](https://github.com/camunda/camunda/issues/68316#issuecomment-6857830554). The slow hosts show most without secondary storage. gRPC with Elasticsearch shows the same zone pattern (zone d: about 33% fewer records per CPU-second), but it is rejected at 45 to 58% in every zone because of exporter backpressure, and the REST variants show no clear zone effect.

We only measured `n2-standard-4` and `n2-standard-8` in one region, and the effect depends on the workload. A workload that behaves like the `sysbench` test can land on the slow class of an `n2` pool without `min_cpu_platform` and see the same unexplained difference between identical deployments.

## Recommendations and next steps

- Set `min_cpu_platform` to Ice Lake for `n2` pools (a minimum of Cascade Lake still allows the slow class), or benchmark a sample of fresh nodes before you trust numbers from a new pool, zone, or machine type.
- Plan for the cost of pinning: GKE re-creates the node pool to apply it. Google also points out that a minimum platform reduces the pool of available hardware, so capacity in a zone can be lower.
- Consider newer machine families. For CPU-bound workloads Google recommends Gen4 VMs: the N4 variants (`n4`, `n4d`, `n4a`), or the C4 variants (`c4`, `c4d`, `c4a`) for better performance. In their tests N4 gave a better cost to performance ratio than N2. Gen4 VMs need Hyperdisk instead of the older SSD persistent disks. We did not test them yet.
- Check the cheap things first when identical clusters differ: backpressure, throttling, events, configuration, then the host.

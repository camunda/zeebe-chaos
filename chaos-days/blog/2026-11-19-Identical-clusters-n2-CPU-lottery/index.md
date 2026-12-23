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

We run the same load test every day. On some days it ran clean, on others the cluster rejected almost half of the requests, with the same configuration and no relevant code change. We had seen this pattern several times before, and in November 2026 we finally investigated it as an [incident](https://github.com/camunda/camunda/issues/68316). There was more than one cause. This post is about the most surprising one, because it can affect other workloads too.

**TL;DR:** Our clusters were identical, but the machines below them were not. GKE `n2` nodes came in a fast and a slow variant that looked the same from the outside, and the slow one reached less than 40% of the speed in a CPU benchmark. Pinning our node pools to a newer CPU platform (`min_cpu_platform` set to Ice Lake) removed the slow variant.

<!--truncate-->

## Chaos Experiment

We did not inject a fault this time. The chaos was already there, and we had to find out where it came from.

### Expected

Identical clusters under the same load should deliver the same throughput. We accept a deviation of 5 to 10%, because some variation is normal in the cloud. If one of them is much worse, we expect to find a reason in the cluster, such as a restart, a leader change, or a different configuration.

### Actual

#### What we saw

Every run starts with a short overload, while the brokers warm up. On a good day the cluster recovers within minutes and rejects few requests afterwards. On a bad day it never recovers: it keeps rejecting about 40 to 50% of the requests for the rest of the run. We call such a cluster stuck.

![Daily runs: rejected requests over ten working days, and CPU throttling on a good and a bad day](daily-runs.svg)

*Rejected requests are the median of hourly samples while the brokers were busy, so the short overload at the start hardly counts. Throttling is the share of throttled CPU periods across all brokers, over ten minutes.*

Half of these ten runs got stuck. The others were not all perfect, but clearly better. The brokers of a stuck cluster were throttled much more, and they processed about a quarter fewer records with the same amount of CPU.

The chart shows our test without secondary storage, which means without a database such as Elasticsearch behind the brokers. We saw the effect most clearly there, because the throughput depends mainly on the CPU of the brokers. The cluster had three brokers with 3 CPUs each and three partitions, and the test started 500 process instances per second.

#### It was not the cluster

We started with the usual suspects. There was no restart that explained the bad runs, the configuration was the same, and an older image behaved just like the new one.

Then we compared the brokers with each other. In several stuck clusters, some brokers got much less work done with the same CPU time, and they were throttled more. All brokers ran the same code, so we suspected something below them: the node, its other users, or the virtualization.

#### It was the node

To rule out our own load, we ran a small CPU benchmark on fresh, idle `n2-standard-4` nodes:

```bash
sysbench cpu --threads=1 --time=15 run | grep 'events per second'
```

The nodes fell into two groups, with nothing in between:

| | Fast nodes | Slow nodes |
|---|---|---|
| `sysbench` events per second | about 2600 | about 970 |
| CPU model and flags | identical | identical |
| CPU platform reported by Google | Cascade Lake | Cascade Lake |
| CPU frequency in `/proc/cpuinfo` | 2799.998 MHz | about 2800.2 MHz |
| Steal time | 0 | 0 |

The slow nodes are a real trap, because everything we normally check looks fine. The machine type and the CPU model are the same, and even the steal time is zero. The benchmark is what gives them away.

:::note

The only difference we could see without a benchmark was tiny: the CPU frequency reported in `/proc/cpuinfo`. Fast nodes reported exactly 2799.998 MHz, slow nodes slightly more than 2800 MHz. It matched the benchmark on all 12 Cascade Lake nodes we compared. We do not know why, but it was a quick way to spot slow Cascade Lake nodes.

We first saw the slow nodes mostly in one zone (`europe-west1-d`). Later they showed up in the other zones as well.

:::

#### How a slow node breaks the whole test

Our daily stress tests ran close to the limit of the cluster. With three fast nodes, the cluster could usually work off the overload from the start. With a slow node, it could not keep up, and it stayed stuck. In the eight clusters we compared, all clusters with only fast nodes recovered, and all clusters with a slow node stayed stuck, at least partly.

The load mattered as well. When we halved it, a stuck cluster recovered within minutes. When we restored it, the cluster got stuck again.

This also fits the mix of good and bad days. Every day the test started a new cluster, and whether it landed on a slow node was a matter of luck.

#### How we fixed it

Our first idea was to move the tests to a zone that looked clean. That did not help, because slow nodes showed up there as well.

What helped was choosing the CPU platform. The `n2` family runs on [two platforms](https://docs.cloud.google.com/compute/docs/general-purpose-machines#n2_series), Cascade Lake and the newer Ice Lake. Without a minimum platform, small machines normally get Cascade Lake, and that is where we found both the fast and the slow nodes. We set `min_cpu_platform` to Ice Lake for all our `n2` node pools and benchmarked the nodes again. The slow group was gone.

That alone did not make every run clean. We also had to give the brokers more CPU and remove bottlenecks in our own test setup. Since then, identical clusters are within about 10% of each other, as we expected in the first place.

#### What we could not explain

It would be easy to explain if the slow nodes were Cascade Lake and the fast ones Ice Lake. But before the fix, both the fast and the slow nodes were reported as Cascade Lake, with exactly the same CPU model. The nodes we got after the fix were clearly reported as Ice Lake, with a different CPU model.

So either the same CPU platform comes in two speeds, something on the shared host slows some nodes down, or the reported platform does not tell the whole story. We cannot tell from the outside, so we asked Google. They confirmed that performance can differ between CPU platforms, and that without a minimum platform the assignment depends on what is available. That does not explain why both groups were reported as Cascade Lake.

We also saw a single broker that was slow for hours after the fix and then recovered on its own. We suspect a noisy neighbor, but we could not prove it.

## Conclusion

Identical clusters are only identical if the machines below them are. The slow nodes were not our only problem, the [incident summary](https://github.com/camunda/camunda/issues/68316#issuecomment-6857830554) lists the others, but they were the hardest to see.

We measured this with small `n2` machines in one region, so your numbers may look different. If you run CPU-heavy workloads on `n2`, this is what we recommend:

- **Pin the CPU platform.** Set `min_cpu_platform` to Ice Lake. A minimum of Cascade Lake is not enough. This means replacing the node pool, and Google notes that fewer machines are available to choose from.
- **Benchmark your nodes.** If identical deployments behave differently and the usual checks look fine, run a short CPU benchmark on the nodes.
- **Consider a newer machine family.** Google recommends the fourth generation (such as N4 or C4) for CPU-bound workloads. We have not tested it yet.

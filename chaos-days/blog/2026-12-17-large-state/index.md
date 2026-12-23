---
layout: posts
title:  "Large state: more than a million active process instances"
date:   2026-12-17
categories:
  - chaos_experiment
  - bpmn
tags:
  - availability
  - performance
authors:
  - zell
  - jon
  - tanya
---

# Chaos Day Summary

Today Chris, Tanya and Jon looked at how a cluster behaves with a large state (many active process instances that do not complete). The question comes from [Benchmark and document large-state / high concurrent process instance capacity (250k+ PIs) (#60651)](https://github.com/camunda/camunda/issues/60651).

We ran the `stress` scenario without workers, so that every created instance stayed active. We then did several experiments to get a better understanding of how large states could influence Camunda.

<!--truncate-->

**TL;DR:**

- Without workers, the cluster accumulated about 1 million active process instances per hour, with stable processing and exporting. The latency of the k6 "search for active process instances" test went up slowly, to a few hundred milliseconds.
- When the workers started, the brokers were CPU throttled at up to 100%. The exporters fell behind by more than a million records within minutes, and the p99 latency of the k6 deployment tests went above 1 second.
- A broker whose disk was deleted got its state back with a snapshot replication. The broker was not ready for a few minutes, and this time grows with the snapshot size.
- The partitions wrote 4 to 6 times more records to the log than they processed. Elasticsearch received even more documents.
- **Update:** 8.8 and 8.9 behave similarly, see [Update: 8.8 and 8.9](#update-88-and-89).

## Chaos Experiment

### Setup

The cluster ran in the namespace `c8-chaos-big-state` of our benchmark cluster:

- **Cluster:** 3 × Camunda brokers, 3 partitions, replication factor 3, 64 GiB SSD volume each, using Elasticsearch as the secondary storage
- **Load:** the `stress` scenario, which creates 300 process instances per second. Each instance gets the [`typical_payload.json`](https://github.com/camunda/camunda/blob/main/load-tests/load-tester/src/main/resources/bpmn/typical_payload.json) payload of 538 bytes.

### Accumulate a large state

We initially started the experiment with workers explicitly turned off: this provides a quick way to accumulate many process instances and simulate a "large state".

The number of active process instances grew linearly: after about an hour, each partition had about 400,000 active instances:

![Zeebe dashboard at 10:08, without workers](01-overview-no-workers.png)

In comparison, in our [daily stress test](https://github.com/camunda/camunda/blob/main/load-tests/README.md#daily-load-tests-stress-test), which runs our default workers configuration, we only have a handful of active instances:

![Active instances: chaos cluster on the left, daily stress test on the right](02-active-instances-vs-daily.png)

However, we already observed a difference in behavior between the daily stress test and our experiment:

1. In our experiment, processing and exporting stayed at about 3,000 records per second per partition, and the exporters kept up.
2. In the daily stress test though, the export backlog keeps growing.

In the daily stress test, the workers complete the jobs and the process instances, which writes more records to the log. Our experiment only created process instances, so the exporters had fewer records to export. The daily stress test writes more records than the exporters can export to Elasticsearch, while our experiment stayed below that limit.

![Records not exported: chaos cluster on the left, daily stress test on the right](03-not-exported-vs-daily.png)

As a side effect of the growing number of active instances, we also took a look at the recent "read-only" tests we added: k6 runs simple read requests against the Camunda API. Here, we run a search for active process instances, and the larger state increases the latency of the search requests from \<50 ms to over 200 ms later on:

![k6 data-read test: chaos cluster on the left, daily stress test on the right](04-search-latency-vs-daily.png)

### Restarting workers

#### Expected

* The workers complete jobs at the same rate as in the daily stress test, or higher.
* The export backlog increases, as in the daily stress test.

#### Actual

Just after the workers started, the cluster had more than 1.5 million total active instances across the 3 partitions:

![Active instances at the peak](05-active-instances-peak.png)

Around 10:42, we restarted the workers, which then started to complete about 600 jobs per second. Processing per partition went up about 3 times, but exporting only went up a little:

![Processing and exporting per partition, the red arrows mark the restart of the workers](18-processing-exporting-workers.png)

However, the exporters were not able to keep up: within minutes, more than a million records waited for export on each partition. This is similar to what we originally saw when we compared with our daily stress test:

![Records not exported and not processed after the start of the workers](08-not-exported-workers.png)

When the workers restarted, the p99 latency of the search for active process instances also doubled:

![k6 search latency after the start of the workers](07-search-latency-workers.png)

We had a look at low-level resource usage and we saw that when the workers were started, the brokers were quickly CPU throttled, close to 100%, for about 20 minutes. This has an effect on the API of Camunda itself: in addition to the "search for active process instances" requests explained above, we are also making regular "create a new deployment" requests. In this case, we can see that:

* The p99 latency of the `POST /v2/deployments` requests went above 1 second during the same period:
  ![k6 latency of POST /v2/deployments](19-deployment-latency-percentiles.png)
* The p99 processing duration of `PROCESS_INSTANCE_CREATION.CREATE` went up about 5 times:
  ![CPU throttling and record processing duration](09-cpu-throttling.png)

After the workers started, the number of active instances went down but the disk usage grew up to about 4 times. Looking a bit deeper into the metrics, we saw that the number of log segments per partition went up about 10 times: the brokers cannot compact these log segments while the exporters have not exported them to the secondary storage yet:

![Active instances, disk usage, log segments and snapshot size](13-state-and-disk.png)

When the workers started, the snapshot of each partition was at its largest, about 350 MB. It went down to about 250 MB while the workers completed instances.

:::note
In the screenshots above, latency drops back to close to zero around 11:15 after we stopped the workers again. See below for the follow-ups.
:::

##### About "write amplification"

We had a small digression on write amplification: we looked at why the exporters could not keep up and saw that the CPU usage of Elasticsearch was relatively high, and it was "really at its limits" since the workers started, when the rate of records to export roughly doubled:

![CPU usage, CPU throttling and disk I/O of Elasticsearch](24-elasticsearch-load.png)

We were a bit surprised to see the high write rate of 130 MB/s from Elasticsearch and then compared what the brokers process with what they write. The brokers wrote 4 to 6 times more records to their log than they processed:

![Records processed, written and skipped by the brokers](25-throughput-overview.png)

1. Before the workers started, the 3 partitions processed about 1,500 records per second in total.
2. They wrote about 6 times more records to the log.

The records written to the disk include the commands but also all the events (and there are a lot of them!): element activating, activated, completing, completed, sequence flow taken, and more.

Then, the exporters write the same data into several Elasticsearch indices, depending on how they will be used by the other applications later, which multiplies it again by about 3 (hence the larger disk I/O values in the Elasticsearch panel above). It is not clear at the moment how we should investigate this problem.

---

At 11:15, about 30 minutes after their restart, we stopped the workers again to grow the state.

The first broker experiments below happened while the workers were still running.

### Restarting a broker

We then experimented with stopping brokers on the large state. The first experiment was only about restarting a broker.

#### Expected

We were expecting the cluster to quickly recover with minimal disruption.

#### Actual

At about 10:52, we deleted the pod `camunda-1` and during the restart, the throughput dropped for a short time:

1. For the partition that the pod led, the throughput decreased by about a third compared to before the restart.
2. For the other partitions, the impact was negligible.

After the restart, `camunda-1` was a follower of all partitions: `camunda-0` took over the leadership of partition 2. We [added a new visualization](https://github.com/camunda/camunda/pull/73952) to see which broker is the leader for which partition:

![Partition leaders over time](20-partition-leaders.png)

### Losing a broker's disk

We also experimented with the "loss of a broker's disk" and what the impact of the large state on a brand new broker would be.

#### Expected

We were expecting the leaders to send their snapshots to the broker, and the cluster to recover after the snapshot replication.

#### Actual

At about 10:57, we deleted the volume `data-camunda-1` and the pod `camunda-1`. The snapshots were about 250 MB at that time. The leaders sent install requests to `camunda-1`, and the snapshot replication of each partition took about 10 seconds.

The pod `camunda-1` was not ready for about 2 minutes.

![Leader append rate and snapshot replication of camunda-1 and camunda-2](21-snapshot-replication.png)

Around 11:52, the snapshots were about twice as large, and we deleted the volume `data-camunda-2` and the pod `camunda-2`. The follower replication lag to `camunda-2` went up to several GiB, and about half a million records per partition were not replicated to it.

The snapshot replication of `camunda-2` took about 15 seconds per partition, and the pod stayed not ready for more than 4 minutes. With snapshots twice as large, `camunda-2` took twice as long as `camunda-1` to be ready: the recovery time grows linearly with the snapshot size.

![Follower replication lag to camunda-1 and camunda-2](22-follower-replication-lag.png)

After the restart of `camunda-2`, the backpressure of partition 1 went up to 100% for about 3 minutes, and the CPU throttling spiked. The other partitions had no backpressure. During this time, the leadership of partition 1 moved to `camunda-1` for a short time, then to `camunda-0`. The new panel also shows it:

![Partition leaders after the restart of camunda-2](23-partition-leaders-camunda-2.png)

Overall, this is the timeline of the whole session:

![Timeline of the session, with annotations](15-timeline-annotated.png)

### Estimate the capacity from the snapshot size

Chris concluded the session with a back-of-the-envelope calculation.

A snapshot only grows with the active instances, so its size depends on [the payload size](https://github.com/camunda/camunda/blob/04c8cb26b23bea4f0594fa9f394c274a26292d0a/load-tests/load-tester/src/main/resources/bpmn/typical_payload.json) and the number of active instances:

```
snapshot size = payload size × active instances
538 bytes × 1.2 million instances per partition ≈ 600 MB
```

This estimate almost matched the snapshot size of each partition that the dashboard reported at that time.

We don't know the maximum snapshot size yet. Once we know it, the same formula gives the maximum number of active instances for a payload size. For example, if the snapshot size is limited to 1 GiB (an example value, not a known limit):

| Payload per instance | Active instances |
| -------------------- | ---------------- |
| 1 MiB                | about 1,000      |
| 5 KiB                | about 200,000    |

An idea for a future Camunda hack day would be to experiment with a "sizing calculator" that could provide the cluster size information, partition count, disk size, etc. based on the process model, payload size and estimated number of active process instances.

## Conclusion

We did a short experiment to test how Camunda behaves when running with a large state containing more than 1 million active process instances.

We simulated having many active instances by turning off our load test workers; turning them back on significantly increased the load on the cluster, but this was a consequence of the original simulation: the cluster and workers now have to catch up on all the pending instances.

Operations that deal with all the active process instances, such as our synthetic test "search for active process instances", are slowed down by the large state as well.

Restarting brokers or recreating a broker from an empty state has a relatively small impact on the cluster. Two things stood out:

1. The recovery time depends on the size of the data: during recovery (with an empty broker), snapshots must be streamed to the new broker and the time until the broker becomes healthy again scales about linearly with the size of the snapshots, and thus the data on the disk.
2. Restarting the leader of a partition has more impact than restarting a partition follower.

Coming back to the original question, whether Camunda supports 250,000 or more active process instances, the result is positive: with small payloads, the cluster held more than 1 million active instances.

The size of the state depends on the payload: many small instances are fine; many instances with larger payloads should be tested more carefully.

## Update: 8.8 and 8.9

On 2026-12-21 and 2026-12-22, we repeated a similar experiment, using 8.8 and 8.9 on new clusters with the same setup:

1. The starter created 300 process instances per second, without workers, for about 1 to 1.5 hours
2. Then we restarted a broker, deleted a broker's disk
3. Finally, we started the workers for 30 minutes, and deleted another broker's disk.

In both cases, 8.8 and 8.9 behave in a similar way compared to the original experiment. The only difference was about the exporters: at the beginning of the experiment, when the workers are not started yet, exporters were close to their limit and, in one of the 8.8 clusters, started to fall behind around 1 million active instances. This is different from the original experiment where exporters kept a low backlog when workers were down. We did not experiment enough to find the root cause though.

![Records not exported in the 8.8 cluster of 2026-12-22](26-not-exported-8.8.png)

After the workers ran, the exporters fell behind again in all the 8.8 and 8.9 clusters, at 300 process instances per second. In the initial experiment, the backlog also grew after the workers ran, but the starter ran at about twice that rate.

![Records not exported in the 8.9 cluster of 2026-12-22](27-not-exported-8.9.png)

---
layout: posts
title:  "From some home-grown benchmarks to a reliability practice: what we built in 2026"
date:   2026-12-23
categories:
  - organizational
tags:
  - reliability
  - chaos
  - performance
authors: zell
description: "About 6,500 load tests, 153 issues found, and new sizing guides: what we built, broke and learned in one year of reliability testing at Camunda."
image: ./tile.png
---

# From some home-grown benchmarks to a reliability practice: what we built in 2026

**TL;DR:** This year we explored how Camunda 8 behaves under load and under failure, and answered a lot of open questions. The answers are now in our public sizing guides, which we restructured and based on values we test. The results also started discussions that led to bug fixes and better defaults, for example in Optimize, our analytics component. Along the way, our load tests and chaos days uncovered 153 issues, among them two critical bugs that are now fixed. And the tests are no longer only ours: people outside our team started 62% of the load tests that were started by hand. A year ago we [published six goals](https://camunda.github.io/zeebe-chaos/2025/12/11/Building-Confidence-at-Scale:-How-Camunda-Ensures-Platform-Reliability-Through-Continuous-Testing) for reliability testing at Camunda. Here is what we achieved together, what we learned and what comes next.

<!--truncate-->

## What we set out to do

Our load tests started in 2019 as benchmarks for the Zeebe engine. A load test deploys a full Camunda cluster, puts a steady workload on it and measures how it behaves. By the end of 2025 our tests had grown into daily, weekly and release tests plus semi-regular chaos days, where we break something on purpose or explore a limit and write about what we learn. But they still centered on the engine, with one storage and one setup. In December 2025 we formed a central reliability testing team and wrote down what it would do:

1. **Holistic coverage**: test all components of Camunda 8, not only the engine.
2. **Reliability practices**: guidelines that every engineering team can adopt.
3. **Enhanced observability**: detect and diagnose issues quickly.
4. **Chaos engineering**: more complex failure modes, such as network partitions, data corruption and cascading failures.
5. **Performance optimization**: use the tests to find and validate improvements.
6. **Enablement**: help more than 15 product teams run reliability tests themselves.

These goals had no deadline. They set a direction, and there was an order in them. We sorted our work into three topics: **foundation**, **coverage** and **enablement**. First agree on what we test and how we measure it, then cover more of the product, then hand the practice to other teams. In practice the three overlapped all year, but each step made the next one easier.

This is how the year looked, month by month:

![2026 in three lanes: foundation, coverage and enablement, with the milestones of the year](swimlanes.png)

Three stories from this year stand out, and we tell them in more detail below:

- **The settings we do not ship** (section 1): our load tests ran with their own configuration, which had drifted away from a default installation. We only learned that along the way.
- **Sizing** (section 5): tested values replaced most of the estimates, answered open questions and showed what single components, like Optimize, cost the whole system.
- **Protocols** (section 5): it makes a difference whether clients talk to the cluster over REST or gRPC, the two protocols we support, and whether workers get their jobs by push or by polling. We tested several of these combinations over the year, and found a series of bugs in the Java client and its job workers on the way.

## 1. Define the foundations

The foundation came first, because more tests only help if everyone reads them the same way. We wrote down what reliability testing means for us ([reliability testing docs](https://github.com/camunda/camunda/blob/main/docs/testing/reliability-testing.md)). Each type of test now has a question it answers, a workload and a time when it runs:

| Test | Question | Workload | When it runs |
|---|---|---|---|
| **Regression test** | Did this change make the same workload worse? | Our stress workload, a minimal process with a single task, at a fixed rate a little below the capacity of the main branch | Daily on main, weekly on 8.8 to 8.10, and on pull requests |
| **Maximum test** | How much can it take? | The same stress workload, well above the capacity | When we look for the limit or judge a specific change |
| **Endurance test** | Does it drift over days and weeks? | A realistic process with a realistic payload | Weekly, and for every release |

This year we validated the realistic workload with our field teams and against real usage data: by our estimate, it puts more load on a cluster than most of our customers do.

### The settings we do not ship

One lesson hurt in a useful way. In October, a [chaos day on flow control](https://camunda.github.io/zeebe-chaos/2026/10/15/Experiment-with-flow-control) showed that our load tests ran with settings we do not ship. Flow control limits how much work a cluster takes in, so that it does not overload, and we had configured it differently from the default. Our results under high load therefore described our configuration, not the default one. That included our own [comparison of 8.7 with 8.8 and 8.9](https://camunda.github.io/zeebe-chaos/2026/08/14/Camunda-8.7-and-beyond---performance-and-reliability), published two months earlier. We removed the overrides that skewed the results, documented the few we keep ([camunda#66227](https://github.com/camunda/camunda/issues/66227)), and made "test what we ship" a rule.

## 2. Measure what users feel

"The pod is up" is not a reliability signal. The metric we rely on most today is **data availability**: how long it takes from creating a process instance until its data can be queried. For users, that is the difference between "my process ran" and "I can see that it ran". We introduced it at the turn of the year, and it now has a target of 5 seconds at the 99th percentile, which means that 99% of the measurements are faster. The [first chaos day on it](https://camunda.github.io/zeebe-chaos/2026/01/08/Experimenting-with-data-availability-metric) already found two new problems, one of them a fresh regression that limited the maximum throughput.

Around it we defined 23 key metrics ([metrics.md](https://github.com/camunda/camunda/blob/main/load-tests/docs/metrics.md)), report the most important ones to Slack after every daily test, and run basic alerts next to them. One of these alerts caught a regression: processing backlog, lag and execution time had grown 3x to 16x ([camunda#59358](https://github.com/camunda/camunda/issues/59358)), after a change to how the engine retries writes once it reaches a write limit ([camunda#58058](https://github.com/camunda/camunda/pull/58058)). Throughput stayed about the same, so the engine team shortened the wait and accepted the rest as a trade-off. The write limit itself was one of the settings from section 1 that Camunda does not enable by default.

Some of what the tests caught was serious. Two critical bugs stand out, and both are fixed:

- **A restart that broke a partition** ([camunda#49033](https://github.com/camunda/camunda/issues/49033)). Restarting Elasticsearch in the daily test made the exporter, the component that writes process data to the database behind search, fail, and with it a partition, one of the slices a cluster splits its data into.
- **Duplicate keys after a restart** ([camunda#55352](https://github.com/camunda/camunda/issues/55352)). After a PostgreSQL restart, the exporter hit duplicate primary keys, and the weekly test caught it.

They were not the only serious ones: 44 more issues are labeled as high severity, and 30 of those are already resolved. In total, 153 GitHub issues opened since December 2025 are labeled as found by our load tests and chaos days, and 100 of them are already closed. They range from product bugs to improvements and problems in our own load test tooling.

![Issues found by load tests and chaos days per month, split into closed and still open](discovered.png)

## 3. Test the product users run

As the foundation grew, we widened the coverage, because a test only tells you about the setup it runs. Elasticsearch was covered from the start. During the year we added OpenSearch, PostgreSQL and a mode without secondary storage (the database behind search, Operate and Tasklist), the full default setup with Optimize, login through OpenID Connect (OIDC) with Keycloak, Connectors (deployed, but not under load yet), and weekly tests for the stable branches. Each storage brought its own class of bugs, from exporter failures on database restarts to a mode that no longer deployed with the Helm chart. Finding them in our tests is what the coverage is for.

The picture follows the data through Camunda 8 from left to right and shows what our load tests covered a year ago, what we added, and what is still missing. Below it are the environments, versions and workloads we test with. The test on Amazon ECS belongs to the engineers who build that deployment; they run it with our tooling:

![The data flow through Camunda 8, from the clients over the API and the engine to the secondary storage and Optimize, and the environments, versions and workloads we test with. It marks what our load tests covered in December 2025, what we added in 2026 and what they do not cover yet](coverage.png)

A dashed box does not mean untested: SaaS and backups were part of this year's chaos days, and our automated chaos experiments on SaaS also scale clusters. The login with Auth0 comes from SaaS as well; a year ago, our Self-Managed load tests ran without any login. We do not test the frontends themselves yet, but we do test the path their data takes. Operate and Tasklist show what the exporter wrote and the REST API returns, and our tests put load on the exporter and on that API. For Optimize, we cover the import and the API that evaluates the reports.

## 4. Break things on purpose

We published 27 chaos day posts this year, five of them by engineers from other teams, on backups, recovery time and our Amazon ECS deployment. An experiment is only worth it if something changes afterwards, so we turned the results into sizing docs, bug fixes and issues for the product teams. Our own experiments focused on failures that operators run into:

- **Slow disks.** HDDs instead of SSDs [cost about 50% throughput](https://camunda.github.io/zeebe-chaos/2026/06/19/Using-slow-disk-with-Camunda/) on primary storage and about 70% on Elasticsearch. The docs now recommend SSDs with [4,000 sustained disk operations per second (IOPS) per broker](https://docs.camunda.io/docs/components/best-practices/architecture/sizing-self-managed/#disk-iops) (a node that runs the engine) for production workloads like our baseline.
- **Rolling restarts.** Broker restarts [cut throughput sharply](https://camunda.github.io/zeebe-chaos/2026/11/24/Rolling-restarts-on-SaaS-and-SM); on SaaS, spacing them out with the Kubernetes setting `minReadySeconds` softened the impact. A [follow-up](https://camunda.github.io/zeebe-chaos/2026/11/26/Missing-client-connect-timeout) found that REST workers that connect through a headless Kubernetes Service (one without its own load balancing) could stall for minutes after a restart of the gateway, which takes the requests of the clients, because the Java client had [no connect timeout](https://github.com/camunda/camunda/issues/71329); the fix is backported to 8.8, 8.9 and 8.10.
- **Worker outages.** When workers come back after downtime, a backlog of jobs has to compete for them. That exposed a gap in job push, also called job streaming, where the cluster sends jobs to the workers instead of waiting for them to ask: pushed jobs never enter the pool that workers poll from ([camunda#59631](https://github.com/camunda/camunda/issues/59631), still open).

Some failures we did not inject but met anyway, because they came from the machines below our clusters:

- **Machines that disappear.** Preemptible machines are cheaper because the cloud provider can take them back at any time. That ignores the Kubernetes limits on how many instances may be down at once, and one such reclaim degraded an OpenSearch load test through an [upstream bug](https://github.com/opensearch-project/OpenSearch/issues/19150).
- **Machines that are not equal.** Identical clusters gave different results, because the Google Cloud `n2` machines below them came in [a fast and a slow variant](https://camunda.github.io/zeebe-chaos/2026/11/19/Identical-clusters-n2-CPU-lottery) that looked the same from the outside. Pinning a newer CPU platform removed the slow one.

## 5. Turn measurements into decisions

The most useful results changed defaults and guidance, not only code.

### Sizing: how big does my cluster need to be?

This is one of the first questions Camunda users ask, and this year we put our answer on a new level. Parts of the old guidance rested on measurements from a very early version, and the Self-Managed table was only an example of a possible configuration. In spring, [Max](https://github.com/MaxTru) [restructured](https://github.com/camunda/camunda-docs/pull/8202) the [sizing guide](https://docs.camunda.io/docs/components/best-practices/architecture/sizing-your-environment/), and we built on that all year:

- **Tested values**: the [baseline tables](https://docs.camunda.io/docs/components/best-practices/architecture/sizing-self-managed/) show what our load tests run with.
- **More than one database**: a year ago, the guide did not mention OpenSearch or PostgreSQL. Now there is one baseline for Elasticsearch and OpenSearch, and one for PostgreSQL. The [PostgreSQL benchmark results](https://docs.camunda.io/docs/self-managed/concepts/secondary-storage/rdbms-benchmark-results/) add what to expect: about 70% of the write throughput of Elasticsearch on the same hardware.
- **Answers to questions we kept hearing**: what Optimize costs, [which protocol to use](https://docs.camunda.io/docs/apis-tools/choose-between-rest-and-grpc/), and how to size workers, disks and [physical tenants](https://docs.camunda.io/docs/components/best-practices/architecture/sizing-physical-tenants/), which are isolated tenants that share one cluster.
- **The why behind the numbers**: a new [data flow page](https://docs.camunda.io/docs/components/best-practices/architecture/data-flow/) explains what drives sizing.

Optimize has a large effect on sizing. [Enabling it](https://camunda.github.io/zeebe-chaos/2026/06/10/Impact-of-Optimize-on-Camunda/) cost 22% throughput under stress, measured in June with the flow control settings from section 1. Under a realistic workload, Elasticsearch held 3.6 times as much data after two days. A series of experiments traced most of the disk use to object variable flattening, which stores every field of a nested variable as a variable of its own. In a [controlled test](https://camunda.github.io/zeebe-chaos/2026/07/09/Optimize-Object-Variable-Flattening), turning it off cut Optimize's share of the disk from 63% to 8%. It is [off by default on Self-Managed from 8.10](https://github.com/camunda/camunda/pull/60587).

Our tests also showed that Optimize loses data for good when its import falls further behind than the exported records are kept. Our own load tests kept them for only one day, so we raised that, and the sizing guide now says [how long to keep them](https://docs.camunda.io/docs/components/best-practices/architecture/sizing-your-environment/#zeebe-record-ilm-retention). Another finding is [still open](https://github.com/camunda/camunda/issues/54271): at scale, the index layout of Optimize runs out of Elasticsearch shards, the pieces an index is split into.

### Protocols: REST or gRPC, push or polling

REST is the API we recommend, but our load tests used gRPC, a binary protocol, by default. In April we switched them to REST to test what our users use, and learned a lot on the way. A [chaos day](https://camunda.github.io/zeebe-chaos/2026/04/02/REST-API-and-OIDC) before the switch traced throughput drops to a bug in the Java client that sent expired tokens under high load. And REST was slow enough in our tests to hide other regressions, so we moved the weekly and release tests back to gRPC for a while.

After performance work on the REST path, REST became [the default again](https://github.com/camunda/camunda/pull/61457) in September, for every version except 8.7. The remaining difference is now in the [sizing guide](https://docs.camunda.io/docs/components/best-practices/architecture/sizing-your-environment/#protocol-rest-or-grpc): REST uses about 10 to 15% more broker CPU, and reaches up to about 14% less throughput once the brokers run out of CPU.

How workers get their jobs matters as well. They can poll for them over REST or gRPC, or have the cluster push them. On 8.7, we compared the three with [idle workers](https://camunda.github.io/zeebe-chaos/2026/11/19/Idle-workers-and-job-polling-load), which cost CPU even when there is nothing to do: long polling over REST was the most expensive, over gRPC it was clearly cheaper, and job push removed almost all of the overhead.

Testing these paths under load and under failure also uncovered more than a dozen bugs in the Java client, its job workers and the way the cluster hands out jobs: workers that stopped polling for good, jobs that ran too late or were pushed too often, and job streams that were cut every few minutes. Several of them came out of one [chaos day on worker downtime](https://camunda.github.io/zeebe-chaos/2026/08/06/worker-downtime-throughput-recovery/). More than half are fixed by now, and we keep pushing for the rest.

We also learned to verify the instrument before blaming the product. Two REST anomalies in autumn came from our own load tester, once from [requests piling up in its queue](https://camunda.github.io/zeebe-chaos/2026/10/01/Investigating-load-tester-limits) and once from [reads and writes sharing one client](https://camunda.github.io/zeebe-chaos/2026/10/08/REST-Performance-validating-with-k6).

## 6. Make it run without us

A practice that depends on a few people does not scale to 15 teams. So we spent a lot of time on the boring part: one workflow per purpose (daily regression, weekly endurance, release and pull request tests), tests that check the generated setup of every stable branch and that it still starts, [`loadtestctl`](https://github.com/camunda/camunda/pull/64900) so that checking a running test and reporting on it is a command and not a ritual, [k6](https://k6.io) as a second load generator, and automatic cleanup so tests stay cheap.

Much of it now runs on a schedule. In December 2025 we started 10 load tests per week automatically, all against the main branch with Elasticsearch. Today it is 70 per week, 25 of them short checks that a release of every version still installs. They run across five versions, three secondary storages and the mode without one, REST and gRPC, Kubernetes and Amazon ECS, and one or two regions. The daily results are collected, compared and posted to Slack without anyone touching them. A pull request can get the same treatment: a label starts a load test, and a comment on the pull request compares the result with the latest daily test. All of this adds up to about 2,600 automated load tests since December 2025: 2,100 from our daily, weekly and release workflows, and 500 on pull requests.

The number we care about most is a different one: how often people start a test themselves. On top of the automated tests, about 3,900 load tests were started by hand since December 2025: about 1,500 by our team, and 2,400, or 62%, by 42 people outside of it. By hand means that a person started the test, in GitHub Actions or from their own machine. We counted all of these tests in the audit logs of our test clusters, up to December 23.

![Load tests started by hand per month and the number of people starting them, December 2025 to December 2026](adoption.png)

Some of the core teams already build their own tests on top: engineers working on our Amazon ECS deployment added a weekly load test for it, and another engineering team added tests for physical tenants to see how much a noisy one affects its neighbours. Our tooling is already used in the field as well. Now we want to bring it to a wider audience.

## Where we are now, and what is next

We made progress on all six goals from last December, and none of them is finished. Not everything worked out this year. The basics took longer than we had hoped, so three topics are still ahead of us:

- **Harder chaos experiments**: after slow disks, restarts and worker outages come network partitions, data corruption and cascading failures.
- **More coverage**: load tests against our SaaS environment do not run every week yet ([camunda#42277](https://github.com/camunda/camunda/issues/42277)), and Connectors and the frontends are not under load yet.
- **Clear service level objectives (SLOs)**: data availability has a target, but the other metrics do not have one that we agreed on with the product teams ([camunda#43997](https://github.com/camunda/camunda/issues/43997)).

One new topic came out of this year's work: we plan to **make our load tester public**, so that you can run the same kind of load tests against your own setup ([camunda#51191](https://github.com/camunda/camunda/issues/51191), [camunda#51192](https://github.com/camunda/camunda/issues/51192)).

If you run Camunda and a number in our sizing docs looks off for your workload, tell us. That is exactly the feedback this practice runs on.

## Thank you

This was a team effort, by a team of two to three engineers and many people around it. It is always hard to thank everyone without forgetting someone, but we still want to try.

[![Jon](https://github.com/multani.png?size=80)](https://github.com/multani)
[![Pranjal](https://github.com/pranjalg13.png?size=80)](https://github.com/pranjalg13)
[![Tanya](https://github.com/tanya-marfel.png?size=80)](https://github.com/tanya-marfel)
[![Patrick](https://github.com/kellervater.png?size=80)](https://github.com/kellervater)
[![Max](https://github.com/MaxTru.png?size=80)](https://github.com/MaxTru)
[![Angel](https://github.com/afgambin.png?size=80)](https://github.com/afgambin)
[![Carlo](https://github.com/entangled90.png?size=80)](https://github.com/entangled90)
[![Sebastian](https://github.com/megglos.png?size=80)](https://github.com/megglos)
[![Falko](https://github.com/falko.png?size=80)](https://github.com/falko)
[![Deepthi](https://github.com/deepthidevaki.png?size=80)](https://github.com/deepthidevaki)
[![Houssain](https://github.com/houssain-barouni.png?size=80)](https://github.com/houssain-barouni)
[![Panos](https://github.com/panagiotisgts.png?size=80)](https://github.com/panagiotisgts)
[![Lena](https://github.com/lenaschoenburg.png?size=80)](https://github.com/lenaschoenburg)
[![John](https://github.com/lilspikey.png?size=80)](https://github.com/lilspikey)
[![Yohan](https://github.com/yohanfernando.png?size=80)](https://github.com/yohanfernando)
[![Christian](https://github.com/stoerti.png?size=80)](https://github.com/stoerti)
[![Matthew](https://github.com/mkavanagh.png?size=80)](https://github.com/mkavanagh)
[![Alexandre](https://github.com/ajanoni-camunda.png?size=80)](https://github.com/ajanoni-camunda)

[Jon](https://github.com/multani) hardened our load test setup and the infrastructure below it, built the SLO foundation and the k6 load testing path, made our chaos tooling secure, and did many more things. Thank you, Jon, without you we would not be here.

[Pranjal](https://github.com/pranjalg13) drove the Optimize metrics, the quick PR load tests and the first rounds of sizing tests. [Tanya](https://github.com/tanya-marfel) joined in December, has already been part of the large-state experiments, and wrote [guidelines and a skill](https://github.com/camunda/camunda/pull/73347) for reviewing the reliability of client and gateway code to improve overall quality and find issues earlier.

[Patrick](https://github.com/kellervater) from our Infra team set up the new Google Kubernetes Engine (GKE) clusters that our load tests run on and drove the move to them. Every test in this post that ran there builds on that work.

[Max](https://github.com/MaxTru) started the new sizing guide and wrote its first version together with us. Much of what we measured this year found its place there. [Angel](https://github.com/afgambin) worked on the restructuring too, and has reviewed and supported our changes to the sizing pages ever since.

[Carlo](https://github.com/entangled90), a distributed systems engineer, worked with us on performance questions, investigated incidents and made several improvements. [Sebastian Bathke](https://github.com/megglos), a field engineer, pushed for the REST fixes, brought throughput and query latency targets from real projects, made it possible to [run your own process models and workload](https://github.com/camunda/camunda/pull/72989) with our load tester, and already uses it in the field.

[Falko](https://github.com/falko), also a field engineer, was a regular sounding board. Falko gave us valuable feedback on our metrics and dashboards and input for the sizing guidance.

[Deepthi](https://github.com/deepthidevaki) added the weekly [ECS load test](https://github.com/camunda/camunda/pull/51755) and the first [physical tenant option](https://github.com/camunda/camunda/pull/57302), and wrote the sizing guidance for physical tenants. [Houssain](https://github.com/houssain-barouni) extended the option to [any number of tenants and every storage type](https://github.com/camunda/camunda/pull/61166), and [Panos](https://github.com/panagiotisgts) contributed the [dual-region support](https://github.com/camunda/camunda/pull/66377). [Lena](https://github.com/lenaschoenburg) used our load tests regularly, found bugs with them, and wrote a chaos day post on [recovery time with different backup schedules](https://camunda.github.io/zeebe-chaos/2026/03/19/RTO-with-varying-backup-schedules).

[John](https://github.com/lilspikey) ran more load tests than anyone else outside our team, more than 500 since December 2025, to check changes to data availability, archiving and the relational database exporter while building them. [Yohan](https://github.com/yohanfernando) added the [option to run our load tests with OpenSearch](https://github.com/camunda/camunda/pull/43699) and keeps using them for the work on archiving. [Christian](https://github.com/stoerti) brought the relational databases into our load tests: [PostgreSQL first](https://github.com/camunda/camunda/pull/43005), then [MySQL, MariaDB, SQL Server and Oracle](https://github.com/camunda/camunda/pull/49216). That is what we hoped for: engineers who use load tests to build a product with confidence and quality.

Together with John, our heaviest users outside the team were Houssain, [Matthew](https://github.com/mkavanagh), [Alexandre](https://github.com/ajanoni-camunda) and Carlo:

![Top 5 load test users outside our team, December 2025 to December 2026: John 515, Houssain 216, Matthew 193, Alexandre 188, Carlo 169](top-users.png)

Many others across Camunda supported us along the way. If your name is missing here, it is our mistake and not a lack of gratitude. Thank you, everyone!

We are full of energy and ideas, and we look forward to the next year of reliability testing.

## The year in numbers

| | |
|---|---|
| **6,500** | load tests, roughly, since December 2025 |
| **2,600** | of them automated: 2,100 from our daily, weekly and release workflows, about 900 of those short install checks, and 500 on pull requests |
| **3,900** | of them started by hand: 1,500 by our team and 2,400 by people outside of it |
| **46** | people who started tests by hand, 42 of them outside our team |
| **70** | tests scheduled per week, 25 of them short install checks, up from 10 in December 2025 |
| **8** | storage options to test with: seven databases and the mode without secondary storage |
| **27** | people who contributed to our load test code |
| **360** | changes merged to it, roughly, without dependency updates |
| **153** | issues found by load tests and chaos days, 100 of them already closed |
| **27** | chaos day posts, written by 8 authors |
| **23** | key metrics to judge a test |
| **5** | versions under test: 8.7, 8.8, 8.9, 8.10 and the next one |
| **3** | engineers in our team, at most, at any one time |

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
---

# From some home-grown benchmarks to a reliability practice: what we built in 2026

**TL;DR:** This year our load tests and chaos days uncovered 153 issues, among them two critical bugs that are now fixed. The results changed a default in Optimize, our analytics component, and put our public sizing guidance on a new level: restructured, and based on values we test. And the tests are no longer only ours: since April, engineers outside our team started 72% of the manual runs. A year ago we [published six goals](https://camunda.github.io/zeebe-chaos/2025/12/11/Building-Confidence-at-Scale:-How-Camunda-Ensures-Platform-Reliability-Through-Continuous-Testing) for reliability testing at Camunda. Here is what we achieved together, what we learned and what comes next.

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

<!-- data availability was defined in jan 2026 -->
<!-- realistic workload was defined in 2025 -->
![2026 in three lanes: foundation, coverage and enablement, with the milestones of the year](swimlanes.png)

Three stories from this year stand out, and we tell them in more detail below:

- **The settings we do not ship** (section 1): our load tests ran with their own configuration and diverged from the default installations (something we learned on our way through the year)
- **Sizing** (section 5): tested values replaced estimates, covering open questions and impact on the system (like Optimize)
- **Protocols** (section 5): it makes a difference whether to use gRPC or REST, job push for job polling, etc. We tested several scenarios and variations around this year.

## 1. Define the foundations

The foundation came first, because more tests only help if everyone reads them the same way. We wrote down what reliability testing means for us ([reliability testing docs](https://github.com/camunda/camunda/blob/main/docs/testing/reliability-testing.md)) and split our tests by the question they answer 

- **max (stress) load tests** push to the maximum for a bounded time: how much can it take?
- **Regression tests** run at a fixed rate below the measured capacity: did this change make the same workload worse?
- **Endurance tests** run a realistic workload for days: does it drift? We checked that workload against real usage data before we relied on it.

Defining for each a category when to run and how (daily, weekly, release tests) and what workload

### The settings we do not ship

One lesson hurt in a useful way. In October, a [chaos day on flow control](https://camunda.github.io/zeebe-chaos/2026/10/15/Experiment-with-flow-control) showed that our load tests ran with settings we do not ship, so results under high load described our configuration, not the default one. That included our own [comparison of 8.7 with 8.8 and 8.9](https://camunda.github.io/zeebe-chaos/2026/08/14/Camunda-8.7-and-beyond---performance-and-reliability), published two months earlier. We removed the overrides that skewed the results, documented the few we keep ([camunda#66227](https://github.com/camunda/camunda/issues/66227)), and made "test what we ship" a rule.

## 2. Measure what users feel

"The pod is up" is not a reliability signal. The metric we rely on most today is **data availability**: how long until a process instance's data can be queried after it happened. For users, that is the difference between "my process ran" and "I can see that it ran". We introduced it at the turn of the year, and it now has a target of 5 seconds at the 99th percentile, which means that 99% of the measurements are faster. The [first chaos day on it](https://camunda.github.io/zeebe-chaos/2026/01/08/Experimenting-with-data-availability-metric) already found two new problems, one of them a fresh regression that limited the maximum throughput.

Around it we defined 23 key metrics ([metrics.md](https://github.com/camunda/camunda/blob/main/load-tests/docs/metrics.md)) and report the most important ones to Slack after every daily test. Basic alerts, for example on processing lag, run next to them. Together they paid off: one of these alerts kept firing in the daily tests, and comparing 30 days of daily results showed a processing latency regression of 3x to 16x ([camunda#59358](https://github.com/camunda/camunda/issues/59358)). The investigation led to single records that take up to half a second to process.

<!-- we could mention that we found several high severity issues through these tests as well -->

Some of what the tests caught was serious. Two critical bugs stand out, and both are fixed:

- **A restart that broke a partition** ([camunda#49033](https://github.com/camunda/camunda/issues/49033)). Restarting Elasticsearch in the daily test made the exporter, the component that writes process data to the database behind search, fail, and with it a partition, one of the slices a cluster splits its data into.
- **Duplicate keys after a restart** ([camunda#55352](https://github.com/camunda/camunda/issues/55352)). After a PostgreSQL restart, the exporter hit duplicate primary keys, and the weekly test caught it.

In total, 153 GitHub issues opened since December 2025 are labeled as found by our load tests and chaos days, and 100 of them are already closed.

![Issues found by load tests and chaos days per month, split into closed and still open](discovered.png)

## 3. Test the product users run

As the foundation grew, we widened the coverage, because a test only tells you about the setup it runs. Elasticsearch was covered from the start. During the year we added OpenSearch, PostgreSQL and a mode without secondary storage (the database behind search, Operate and Tasklist), then the full default setup with Optimize, login through OpenID Connect (OIDC) with Keycloak, and Connectors (deployed, but not under load yet), and weekly tests for the stable branches. Each storage brought its own class of bugs, from exporter failures on database restarts to a mode that no longer deployed with the Helm chart. Finding them in our tests is what the coverage is for.

The picture follows the data through Camunda 8 and shows what our tests and chaos days covered a year ago, what we added, and what is still missing:

<!-- where it runs does fit with physical tenants and two regions or? or stable brnaches? not sure tbh - maybe we can find bitter visual representation for this  
maybe we can show the flow also from left to right 

supported environments and configurations for our tests maybe? - btw ecs is not owned by us - still they use our tooling afaik
-->

![The data flow through Camunda 8, from the clients over the API and the engine to the secondary storage and Optimize, with what our tests covered in December 2025, what we added in 2026 and what is not in our automated tests yet](coverage.png)

We do not test the frontends themselves yet, but we do test the path their data takes. Operate and Tasklist show what the exporter wrote and the REST API returns, and both are under load in our tests. For Optimize, we cover the import and the API that evaluates the reports.

## 4. Break things on purpose

We published 27 chaos day posts this year, five of them by engineers from other teams, on backups, recovery time and our Amazon ECS deployment. An experiment is only worth it if something changes afterwards, so we turned the results into sizing docs, bug fixes and issues for the product teams. Our own experiments focused on failures that operators run into:

- **Slow disks.** HDDs instead of SSDs [cost about 50% throughput](https://camunda.github.io/zeebe-chaos/2026/06/19/Using-slow-disk-with-Camunda/) on primary storage and about 70% on Elasticsearch. The docs now recommend SSDs with [4,000 sustained disk operations per second (IOPS) per broker](https://github.com/camunda/camunda-docs/pull/10220) for production workloads like our baseline.
- **Rolling restarts.** Broker restarts [cut throughput sharply](https://camunda.github.io/zeebe-chaos/2026/11/24/Rolling-restarts-on-SaaS-and-SM); on SaaS, spacing them out with the Kubernetes setting `minReadySeconds` softened the impact. A follow-up found that REST workers that connect through a headless Kubernetes Service (one without its own load balancing) could stall for minutes after a gateway restart, because the Java client had [no connect timeout](https://github.com/camunda/camunda/issues/71329); the fix is backported to 8.8, 8.9 and 8.10.
- **Worker outages.** When workers come back after downtime, a backlog of jobs has to compete for them. That exposed a gap in job push, also called job streaming, where the cluster sends jobs to the workers instead of waiting for them to ask: pushed jobs never enter the pool that workers poll from ([camunda#59631](https://github.com/camunda/camunda/issues/59631), still open).


<!-- long polling vs job push is good to mention i thin kas we well - or n2 nodes or node preemptions? -->

Some failures we did not inject but met anyway: preemptible machines are cheaper because the cloud provider can take them back at any time. That ignores the Kubernetes limits on how many instances may be down at once, and one such reclaim degraded an OpenSearch load test through an [upstream bug](https://github.com/opensearch-project/OpenSearch/issues/19150).

## 5. Turn measurements into decisions

The most useful results changed defaults or guidance, not only bugs.

### Sizing: how big does my cluster need to be?

This is one of the first questions Camunda users ask, and this year we put our answer on a new level. The old guidance rested on an older SaaS setup and an "illustrative" table. In spring, [Max](https://github.com/MaxTru) [restructured the sizing guide](https://github.com/camunda/camunda-docs/pull/8202), and we built on that all year:

- **One place to look**: the separate resource planning page is now [part of the sizing guide](https://github.com/camunda/camunda-docs/pull/9587).
- **Tested values**: the [baseline tables](https://github.com/camunda/camunda-docs/pull/9867) show what our load tests run with, with [one tab per secondary storage](https://github.com/camunda/camunda-docs/pull/10099).
- **Answers that were missing**: [disk IOPS](https://github.com/camunda/camunda-docs/pull/10220), [REST or gRPC](https://github.com/camunda/camunda-docs/pull/10767), the [cost of Optimize](https://github.com/camunda/camunda-docs/pull/9227), and [physical tenants](https://github.com/camunda/camunda-docs/pull/10172), written by Deepthi.

<!-- drop the written by deepthi or just have a bracket with the author becaudse otherwise it looks like deepthi wrote all of it ? -->

- **The why behind the numbers**: a new [data flow page](https://docs.camunda.io/docs/components/best-practices/architecture/data-flow/) explains what drives sizing.

Optimize has a large effect on sizing. [Enabling Optimize](https://camunda.github.io/zeebe-chaos/2026/06/10/Impact-of-Optimize-on-Camunda/) cost 22% throughput under stress. Under a realistic workload, Elasticsearch held 3.6 times more data after two days. A series of experiments traced most of the disk use to object variable flattening, which stores every field of a nested variable as a variable of its own; in a [controlled test](https://camunda.github.io/zeebe-chaos/2026/07/09/Optimize-Object-Variable-Flattening), turning it off cut Optimize's share of the disk from 63% to 8%. It is [off by default on Self-Managed from 8.10](https://github.com/camunda/camunda/pull/60587).

Our tests also found two Optimize bugs: an import that lost data for good when it fell too far behind ([camunda#56443](https://github.com/camunda/camunda/issues/56443)) and an index layout that runs out of Elasticsearch shards, the pieces an index is split into, at scale ([camunda#54271](https://github.com/camunda/camunda/issues/54271)).

Workers count as well: [idle workers add load](https://camunda.github.io/zeebe-chaos/2026/11/19/Idle-workers-and-job-polling-load) even when they do nothing, and job streaming removes almost all of it. The [docs](https://github.com/camunda/camunda-docs/pull/11047) now explain why.

### REST: test the API we recommend

Camunda 8 clients can talk to the cluster over REST or gRPC, a binary protocol. REST is the API we recommend, but our load tests used gRPC by default. In April we [switched them to REST](https://github.com/camunda/camunda/pull/49938) to test what our users use, and learned a lot on the way. A [chaos day](https://camunda.github.io/zeebe-chaos/2026/04/02/REST-API-and-OIDC) before the switch traced throughput drops to a bug in the Java client that sent expired tokens under high load. The security filters that run on every REST request were a cost we had known about since 2025. They took about 40% of the CPU profile back then, 13% in April, and only [about 8% in October](https://github.com/camunda/camunda/issues/35067).

In our tests, REST was slow enough to hide other regressions. So we moved the weekly and release tests back to gRPC for a while and kept REST in the daily tests, where the gap stayed visible. After performance work on the REST path, REST became [the default again](https://github.com/camunda/camunda/pull/61457) in September, for every version except 8.7. The remaining difference is now in the [sizing docs](https://github.com/camunda/camunda-docs/pull/10767): REST uses about 10 to 15% more broker CPU.

We also learned to verify the instrument before blaming the product. Identical clusters gave different results because the [machines below them were not identical](https://camunda.github.io/zeebe-chaos/2026/11/19/Identical-clusters-n2-CPU-lottery). And two later REST anomalies came from our own load tester, once from [requests piling up in its queue](https://camunda.github.io/zeebe-chaos/2026/10/01/Investigating-load-tester-limits) and once from [reads and writes sharing one client](https://camunda.github.io/zeebe-chaos/2026/10/08/REST-Performance-validating-with-k6).

## 6. Make it run without us

A practice that depends on a few people does not scale to 15 teams. So we spent a lot of time on the boring part: one workflow per purpose (daily stress, weekly endurance, release, PR benchmarks), tests that check the generated setup of every stable branch and that it still starts, [`loadtestctl`](https://github.com/camunda/camunda/pull/64900) so that checking a running test and reporting on it is a command and not a ritual, quick load tests on pull requests, [k6](https://k6.io) as a second load generator, and automatic cleanup so tests stay cheap.

Much of it now runs on a schedule. In December 2025 we started 10 load tests per week automatically, all against the main branch with Elasticsearch. Today it is 54 per week, across five versions, three secondary storages and the mode without one, REST and gRPC, Kubernetes and Amazon ECS, and one or two regions. The daily results are collected, compared and posted to Slack without anyone touching them. A pull request can get the same treatment: a label starts a load test, and a comment on the pull request compares the result with the daily test of the same setup.

The number we care about most is a different one: how often people start a test themselves. From April to November they started about 2,000 successful load test runs by hand, and 72% of them came from 33 engineers outside our team. By hand means that a person started the test in GitHub Actions. Scheduled tests and tests on pull requests are not included, and our run history starts in April. The logs of our test clusters go back further: from December 2025 to March 2026, people created more than 1,000 test environments by hand.

![Successful load test runs per month and the number of people starting them](adoption.png)

Some of the core teams already build their own tests on top: engineers working on our Amazon ECS deployment added a weekly load test for it, and a partner team added tests for physical tenants, isolated tenants that share one cluster, to see how much a noisy one affects its neighbours. Our tooling is already used in the field as well. Now we want to bring it to a wider audience.

## Where we are now

<!-- isnt this duplciated now?! -->

| Goal | What we achieved |
|---|---|
| Holistic coverage | The Orchestration Cluster with Optimize, three secondary storages and the no-storage mode, stable branches; next: SaaS, Connectors under load and the frontends |
| Reliability practices | Test types defined, realistic workload, tests that run with the settings we ship |
| Enhanced observability | Data availability, 23 key metrics, daily reports and basic alerts; next: service level objectives (SLOs) agreed with the product teams |
| Chaos engineering | 27 posts, among them disks, restarts, worker outages, backups and large state; next: harder failure modes |
| Performance optimization | Optimize default changed, protocol and worker guidance, tested sizing tables |
| Enablement | 72% of manual runs by people outside our team, some teams build their own tests; next: a wider audience |

## What is next

Not everything worked out this year. The basics took longer than we had hoped, so three topics from our list are still ahead of us:

- **Harder chaos experiments**: network partitions, data corruption and cascading failures.
- **More coverage**: load tests against our SaaS environment do not run every week yet ([camunda#42277](https://github.com/camunda/camunda/issues/42277)), and Connectors and the frontends are not under load yet.
- **Clear SLOs**: data availability has a target, but the other metrics do not have one that we agreed on with the product teams ([camunda#43997](https://github.com/camunda/camunda/issues/43997)).

New topics came out of this year's work:

- **A public load tester**: we plan to make our load tester public, so that you can run the same kind of load tests against your own setup ([camunda#51191](https://github.com/camunda/camunda/issues/51191), [camunda#51192](https://github.com/camunda/camunda/issues/51192)).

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
[![Matthew](https://github.com/mkavanagh.png?size=80)](https://github.com/mkavanagh)
[![Alexandre](https://github.com/ajanoni-camunda.png?size=80)](https://github.com/ajanoni-camunda)

[Jon](https://github.com/multani) hardened our load test setup and the infrastructure below it, built the SLO foundation and the k6 load testing path, made our chaos tooling secure, and did many more things. Thank you, Jon, without you we would not be here.

[Pranjal](https://github.com/pranjalg13) drove the Optimize metrics, the quick PR load tests and the first rounds of sizing tests. [Tanya](https://github.com/tanya-marfel) joined in December, has already been part of the large-state experiments, and is writing [guidelines and a skill](https://github.com/camunda/camunda/pull/73347) for reviewing the reliability of client and gateway code to improve overall quality and find issues earlier.

[Patrick](https://github.com/kellervater) from our Infra team set up the new GKE clusters that our load tests run on and drove the move to them. Every test in this post that ran there builds on that work.

[Max](https://github.com/MaxTru) started the new sizing guide and wrote its first version together with us. Much of what we measured this year found its place there. [Angel](https://github.com/afgambin) worked on the restructuring too, and has reviewed and supported our changes to the sizing pages ever since.

[Carlo](https://github.com/entangled90), a distributed systems engineer, worked with us on performance questions, investigated incidents and made several improvements. [Sebastian Bathke](https://github.com/megglos), a field engineer, pushed for the REST fixes, brought throughput and query latency targets from real projects, made it possible to [run your own process models and workload](https://github.com/camunda/camunda/pull/72989) with our load tester, and already uses it in the field.

[Falko](https://github.com/falko), also a field engineer, was a regular sounding board. Falko gave us valuable feedback on our metrics and dashboards and input for the sizing guidance.

[Deepthi](https://github.com/deepthidevaki) added the weekly [ECS load test](https://github.com/camunda/camunda/pull/51755) and the first [physical tenant option](https://github.com/camunda/camunda/pull/57302), [Houssain](https://github.com/houssain-barouni) extended it to [any number of tenants and every storage type](https://github.com/camunda/camunda/pull/61166), and [Panos](https://github.com/panagiotisgts) contributed the [dual-region support](https://github.com/camunda/camunda/pull/66377). [Lena](https://github.com/lenaschoenburg) used our load tests regularly, found bugs with them, and wrote a chaos day post on [recovery time with different backup schedules](https://camunda.github.io/zeebe-chaos/2026/03/19/RTO-with-varying-backup-schedules).

[John](https://github.com/lilspikey) ran more load tests than anyone else outside our team, almost 300 since April, to check changes to data availability, archiving and the relational database exporter while building them. [Yohan](https://github.com/yohanfernando) added the [option to run our load tests with OpenSearch](https://github.com/camunda/camunda/pull/43699) and keeps using them for the work on archiving. That is what we hoped for: engineers who use load tests to build a product with confidence and quality.

Together with John, our heaviest users outside the team were [Matthew](https://github.com/mkavanagh), [Alexandre](https://github.com/ajanoni-camunda), Houssain and Carlo:

![Top 5 load test users outside our team, April to November 2026: John 298, Matthew 201, Alexandre 179, Houssain 100, Carlo 81](top-users.png)

Many others across Camunda supported us along the way. If your name is missing here, it is our mistake and not a lack of gratitude. Thank you, everyone!

We are full of energy and ideas, and we look forward to the next year of reliability testing.

## The year in numbers

| | |
|---|---|
| **2,046** | successful load test runs started by hand from April to November, 490 of them in November alone |
| **36** | people who started them, 33 of them outside our team |
| **1,400** | load tests, roughly, deployed by our daily, weekly and release schedules in the same months |
| **54** | load tests scheduled per week, up from 10 in December 2025 |
| **8** | storage options to test with: seven databases and the mode without secondary storage |
| **27** | people who contributed to our load test code |
| **360** | changes merged to it, roughly, without dependency updates |
| **153** | issues found by load tests and chaos days, 100 of them already closed |
| **27** | chaos day posts, written by 8 authors |
| **23** | key metrics to judge a test |
| **5** | versions under test: 8.7, 8.8, 8.9, 8.10 and the next one |

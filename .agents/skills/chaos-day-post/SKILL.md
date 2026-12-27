---
name: chaos-day-post
description: Guides writing, revising and reviewing a chaos day blog post under chaos-days/blog around one story, with checks for terms and claims and a review by a fresh agent. Use when writing, revising or reviewing such a post, or when a draft is hard to follow, reads like an incident log, or collects review comments about confusing numbers, dates or terms.
---

# Chaos Day Post

A good post tells one story: one question, one answer, and the steps between them.

## Why we write these posts

- **Share knowledge (main goal).** What we learn should help people inside and outside Camunda, for example those who run Camunda themselves.
- **Show how we work.** The posts show a wider audience how we test the reliability of Camunda, including what went wrong and what we do not know yet.

So write for a reader outside the team who knows Camunda a little, but not the incident, the team or the test setup.

## Reviewing the post of somebody else

Check it against sections 2 and 3 and report the findings. Do not edit it.

## 1. Agree on the story first

Write it down in a few sentences before drafting, and confirm it with the author. Answer the questions for the kind of post:

| Investigation of a problem | Experiment, comparison or sizing |
|---|---|
| What did we see, and what did we expect instead? | What did we want to know, and what did we expect? |
| What did we check and exclude? | What did we vary, and what did we measure? |
| What was the cause, and what showed it? | What happened, and why, as far as we know? |
| What did we change, and what can the reader do? | What should the reader choose or do? |

If an investigation found several causes, the post covers one. Name the others in one sentence with a link. If the notes answer several independent questions, write several posts that link to each other.

Then go through the experiment notes, dashboards and issues, and list the results and images that the story needs. The rest stays in the notes. A side finding that is worth sharing gets one sentence or its own post, and product bugs go under Found Bugs.

For an existing draft that is hard to follow, write the story down and rebuild the post around it. Polishing single sentences does not fix a missing story.

## 2. Write the post

Run `./newPost.sh "<Title>"` in `chaos-days/` to create the file, then set `authors` (a key from `blog/authors.yml`), `categories` and `tags`. The parts, in order, with their headings:

| Part | Content |
|---|---|
| Intro, under `# Chaos Day Summary` | Two to four sentences: what happened and why it matters to others. |
| `**TL;DR:**`, then `<!--truncate-->` | One paragraph of two to three sentences: the finding, the reason if we know it, and the fix or recommendation. |
| `### Setup`, under `## Chaos Experiment` | Only what the reader needs to follow and judge the results, including limits such as a single run per setup. |
| `### Expected` | What we expected before the experiment. It may differ from the result. |
| `### Actual` | One `####` heading per step of the story, named after what the step shows, such as "It was not the cluster". |
| `#### What we could not explain` | Only if something stayed open. |
| `## Found Bugs` | Only if the experiment uncovered product bugs, with links. |
| `## Conclusion` | The point in one or two sentences, then what the reader can do and what we do next, with links to issues. |
| `## Appendix` | Only for long details that would interrupt the story, such as a manifest with the notes needed to use it. |

With several experiments for the same question, repeat `## Chaos Experiment: <name>` with its own Expected and Actual. Describe a shared setup once, in a `## Setup` before the first one. Delete template sections that stay empty.

Published posts show the target. For each, read the TL;DR and the headings under Actual first. A published post can differ from this skill in details, for example the TL;DR heading. Where it does, follow this skill.

- **One investigation:** [`2026-11-19-Identical-clusters-n2-CPU-lottery`](../../../chaos-days/blog/2026-11-19-Identical-clusters-n2-CPU-lottery/index.md). The steps under Actual are named after what each step shows, such as "It was not the cluster" and "It was the node", and a section lists what stayed unexplained.
- **Many runs of one question:** [`2026-11-26-Missing-client-connect-timeout`](../../../chaos-days/blog/2026-11-26-Missing-client-connect-timeout/index.md). A table at the start of Actual lists what each run changed, and the results at a glance come last. Take the layout, not the length.
- **Several experiments for one question:** [`2026-11-24-Rolling-restarts-on-SaaS-and-SM`](../../../chaos-days/blog/2026-11-24-Rolling-restarts-on-SaaS-and-SM/index.md). A shared `## Setup` comes first, then one `## Chaos Experiment: <name>` per experiment, each with its own Expected and Actual.

In each section:

- **Problem first.** For an investigation, show one simple chart or screenshot of good against bad near the start of Actual.
- **Opening.** Start each experiment and each step with a sentence on what we wanted to find out. Explain a setting or mechanism before showing its effect.
- **Order.** Below the TL;DR, the cause and the fix appear only when the story reaches them. The root cause follows the steps that lead to it. With many runs, list at the start of Actual what each run changed, and show an overview of the results last.
- **Pictures.** If the post depends on how two setups differ, show both in a small diagram.
- **Charts.** Use the charts and screenshots that exist before you plan new ones. The title names the metric and the unit, and the caption says how and over which time it was measured. Every bar or line has the same name in the text. A chart over time shows some minutes before and after the event. Cut screenshots down to the part the text talks about.
- **Style.** Write in the spirit of [Simplified Technical English](https://en.wikipedia.org/wiki/Simplified_Technical_English): short sentences, active voice, one statement per sentence, and the same word for the same thing. Say things directly, without aphorisms or punchlines. Use a list when a paragraph holds several separate facts, and keep prose where one step leads to the next.
- **Terms.** Explain a term in the sentence that first uses it, once, and do not point ahead with "see below". For example: "On a bad day the cluster never recovers. We call such a cluster stuck."
- **Numbers.** Keep the numbers the reader needs to follow the step, rounded. Do not show the same values in a table and in a chart. The text says what it means and does not repeat the values as bullets. Say whether a number is a total or a change.
- **Configuration.** If the result depends on the configuration (sizing, version or setting comparisons), list the deviations from the defaults as [`AGENTS.md`](../../../AGENTS.md) describes. If it does not, one sentence is enough.
- **Dates and names.** Give the month, not the day. Use one simple name for each run, variant or component, such as Run A, and check that it is technically right. Internal cluster names and customer names stay out.
- **Commands and manifests.** Copy them from what actually ran, remove secrets and internal names, and say what you changed. Long ones go to an appendix or behind a link.

## 3. Check the terms and claims

Copy this checklist into your reply. Tick an item only when the post passes it. For an item that fails, leave it unticked, quote the sentence and say what is wrong.

- [ ] List every word with a special meaning in this post, such as "stuck" or "bad day", and check its first use, including the intro, the TL;DR and the headings. Each one is explained there. If the explanation does not fit, use plain words and introduce the term later.
- [ ] Go through every "all", "only", "always", "confirmed" and "the cause", and find the measurement behind it. Narrow the sentence to what was measured.
- [ ] Look for two values that change together and are presented as cause and effect. Mark an explanation that was not tested as a guess.
- [ ] Compare the numbers between the text, the tables and the charts. Fix a difference that changes the message, and leave normal rounding alone.
- [ ] Open each chart and screenshot as an image, not only its Markdown line. The title, the unit and the names of the lines match the text, and the values that the text quotes can be read from it.
- [ ] Look for a fact or a calculation that appears more than once. Each appears once, as [`AGENTS.md`](../../../AGENTS.md) describes.
- [ ] Find the answer in Actual to every expectation. If we had no expectation and only wanted to explore, the post says so.
- [ ] Replace a vague reference, such as "see related posts", with the real link. The post makes sense without links that only work inside Camunda, such as Slack.
- [ ] Check what others told us, such as a cloud provider. It is summarized without leaving out a part that changes the meaning, and without adding conclusions.

## 4. Review

Before you open the PR:

- Let a fresh agent review the post. It takes the place of a reader who was not there. If a different model is available, use one from the mid or top tier that is not the one that wrote the post (for example Sonnet or Opus, not Haiku), and set it explicitly: a subagent started without a model setting usually uses the writer's model. In Claude Code, start the review as a subagent and set its `model`. In other tools, open a new session with that model. Send these two messages in the same conversation, one after the other. Give it the data only in the second message, and do not give it your conclusion:
  1. `You are a reader who knows Camunda a little but was not part of this experiment. Read only <post path> and open the images it shows. List every place where you get lost: undefined terms, jumps in the story, numbers you cannot place. Do not suggest rewrites.`
  2. `Here are the notes and dashboards behind the post: <paths>. List claims that go further than the data, and numbers that differ between text, tables and the images enough to change the message. Quote each one.`
- Check each finding against the data before changing the post.
- After the fixes, run the checklist in section 3 and the review again. Use a new agent, because one that has seen the first version is no longer a cold reader. Repeat until a run finds nothing to fix, and open the PR only then.
- Create an issue for each open question that somebody should follow up on.
- Read the post once from start to end after the last change, because single fixes break the story.
- Run `make install` once and then `make build` in `chaos-days/` to check that the blog builds.

After you open the PR:

- For a comment that asks for more detail, add it only if the reader cannot follow the post or judge the result without it, and keep it short. Otherwise answer in the thread.
- After a change that follows a comment, read the post again and run `make build` again.

---
name: chaos-day-post
description: Use when writing, revising or reviewing a chaos day blog post under chaos-days/blog, or when a draft is hard to follow, reads like an incident log, or collects review comments about confusing numbers, dates or terms.
---

# Chaos Day Post

A good post tells one story: one question, one answer, and the steps between them.

## Why we write these posts

- **Share knowledge (main goal).** What we learn should help people inside and outside Camunda, for example those who run Camunda themselves.
- **Show how we work.** The posts show a wider audience how we test the reliability of Camunda, including what went wrong and what we do not know yet.

So write for a reader outside the team who knows Camunda a little, but not the incident, the team or the test setup.

## 1. Agree on the red line first

Write it down in a few sentences before drafting, and confirm it with the author. Answer the questions for the kind of post:

| Investigation of a problem | Experiment, comparison or sizing |
|---|---|
| What did we see, and what did we expect instead? | What did we want to know, and what did we expect? |
| What did we check and exclude? | What did we vary, and what did we measure? |
| What was the cause, and what showed it? | What happened, and why, as far as we know? |
| What did we change, and what can the reader do? | What should the reader choose or do? |

If an investigation found several causes, the post covers one. Name the others in one sentence with a link. If the notes answer several questions, write several posts that link to each other.

Then go through the experiment notes, dashboards and issues, and list the results and images that the red line needs. The rest stays in the notes, also side findings that are interesting on their own.

For an existing draft that is hard to follow, write the red line and rebuild the post around it. Polishing single sentences does not fix a missing story.

## 2. Write the post

Run `./newPost.sh "<Title>"` in `chaos-days/` to create the file, then set `authors` (a key from `blog/authors.yml`), `categories` and `tags`. The parts, in order, with their headings:

| Part | Content |
|---|---|
| Intro, under `# Chaos Day Summary` | Two to four sentences: what happened and why it matters to others. |
| `**TL;DR:**`, then `<!--truncate-->` | One paragraph of two to three sentences: the finding, the reason if we know it, and the fix or recommendation. |
| `### Setup`, under `## Chaos Experiment` | Only if the reader needs it to follow the post. Keep it short. |
| `### Expected` | What we expected before the experiment. It may differ from the result. |
| `### Actual` | One `####` heading per step of the red line, named after what the step shows, such as "It was not the cluster". |
| `#### What we could not explain` | Only if something stayed open. |
| `## Found Bugs` | Only if the experiment uncovered product bugs, with links. |
| `## Conclusion` | The point in one or two sentences, then what the reader can do. |
| `## Appendix` | Only for long manifests or commands. |

With several experiments for the same question, repeat `## Chaos Experiment: <name>` with its own Expected and Actual. Describe a shared setup once, in a `## Setup` before the first one. Delete template sections that stay empty.

In each section:

- **Problem first.** Show one simple chart or screenshot of good against bad near the start of Actual.
- **Opening.** Start each experiment and each step with a sentence on what we wanted to find out. Explain a setting or mechanism before showing its effect.
- **Order.** Below the TL;DR, the cause and the fix appear only when the story reaches them. The root cause follows the steps that lead to it, and if there are many runs, an overview of all results comes last.
- **Pictures.** If the post depends on how two setups differ, show both in a small diagram.
- **Charts.** Use the charts and screenshots that exist before you plan new ones. The title names the metric and the unit, and the caption says how and over which time it was measured. Every bar or line has the same name in the text. A chart over time shows some minutes before and after the event. Cut screenshots down to the part the text talks about.
- **Terms.** Explain a term in the sentence that first uses it, once, and do not point ahead with "see below". For example: "On a bad day the cluster never recovers. We call such a cluster stuck."
- **Numbers.** Keep the numbers the reader needs to follow the step, rounded. Use one small table or one chart per step, not both (diagrams do not count). The text says what it means and does not repeat the values as bullets. Say whether a number is a total or a change.
- **Configuration.** If the result depends on the configuration (sizing, version or setting comparisons), list for every cluster where it deviates from the shipped defaults, with links pinned to a commit. If it does not, one sentence is enough.
- **Dates and names.** Give the month, not the day. Internal cluster names, run IDs and customer names stay out.
- **Names.** Use one name for each variant or component, and check that it is technically right.
- **Commands and manifests.** Copy them from what actually ran. Long ones go to an appendix or behind a link.

## 3. Check the terms and claims

- List every word that has a special meaning in this post, such as a name for a state of the cluster ("stuck", "bad day") or for a group of nodes. For each, find its first use from the top, including the intro, the TL;DR and the headings. The explanation belongs there. If it does not fit, describe the thing in plain words there and introduce the term later.
- Go through every "all", "only", "always", "confirmed" and "the cause", and find the measurement behind it. Narrow the sentence to what was measured.
- Two values that change together do not show which one is the cause. Mark an explanation that was not tested as a guess.
- Compare the numbers between the text, the tables and the charts. Fix a difference that changes the message, and leave normal rounding alone.
- Every expectation gets an answer in Actual. If we had no expectation and only wanted to explore, say so.
- Replace a vague reference, such as "see related posts", with the real link. The post must make sense without links that only work inside Camunda, such as Slack.
- What others told us, such as a cloud provider, is summarized without leaving out a part that changes the meaning, and without adding conclusions.

## 4. Review

- Before you open the PR, let a fresh agent review the post, if possible one with a different model than the one that wrote it. The team often runs the experiment together, so the agent takes the place of a reader who was not there. Give it the post and the data behind it, but not your conclusion. Ask for:
  - places where a reader who only has the post gets lost
  - claims that go further than the data
  - numbers that differ enough between text, tables and charts to change the message
- Check each finding against the data before changing the post.
- For a comment that asks for more detail, add at most one sentence, and only if the reader cannot follow the post without it. Otherwise answer in the thread.
- Read the post once from start to end after the last change, because single fixes break the red line.
- Create an issue for each open question that somebody should follow up on, and link it.
- Run `make install` once and then `make build` in `chaos-days/` to check that the blog builds.

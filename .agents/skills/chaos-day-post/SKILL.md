---
name: chaos-day-post
description: Use when writing, revising or reviewing a chaos day blog post under chaos-days/blog, or when a draft is hard to follow, reads like an incident log, or collects review comments about confusing numbers, dates or terms.
---

# Chaos Day Post

A good post tells one story: one question, one answer, and the steps between them. The reader was not there and does not know the incident, the team or the test setup.

## 1. Agree on the red line first

Write it down in five sentences before drafting, and confirm it with the author:

1. What did we see?
2. What did we expect instead?
3. What did we check and exclude?
4. What was the cause, and what showed it?
5. What did we change, and what can the reader do?

If there were several causes, the post covers one. Name the others in one sentence with a link.

For an existing draft that is hard to follow, write the red line and rebuild the post around it. Polishing single sentences does not fix a missing story.

## 2. Write the post

Run `./newPost.sh "<Title>"` in `chaos-days/` to create the file. The parts, in order, with their headings:

| Part | Content |
|---|---|
| Intro, under `# Chaos Day Summary` | Two to four sentences: what happened and why it matters to others. |
| `**TL;DR:**`, then `<!--truncate-->` | One paragraph of two to three sentences: the finding, the cause, the fix. |
| `### Expected`, under `## Chaos Experiment` | What we expected before the experiment. It may differ from the result. |
| `### Actual` | One `####` heading per step of the red line, named after what the step shows, such as "It was not the cluster". |
| `#### What we could not explain` | Open questions, stated as open. |
| `## Found Bugs` | Only if the experiment uncovered product bugs, with links. |
| `## Conclusion` | The point in one or two sentences, then what the reader can do. |

In each section:

- **Problem first.** Show one simple chart or screenshot of good against bad near the start of Actual. The caption says what is measured, how, and over which time.
- **Terms.** Explain a term in the sentence that first uses it. For example: "On a bad day the cluster never recovers. We call such a cluster stuck."
- **Numbers.** Keep the numbers the reader needs to follow the step, rounded. Use one small table or one chart per step, not both.
- **Configuration.** If the result depends on the configuration (sizing, version or setting comparisons), list it for every cluster with links pinned to a commit. If it does not, one sentence is enough.
- **Dates and names.** Give the month, not the day. Internal cluster names, run IDs and customer names stay out.
- **Commands.** Copy commands and manifests from what actually ran.

## 3. Check the terms and claims

- List every word that has a special meaning in this post, such as a name for a state of the cluster ("stuck", "bad day") or for a group of nodes. For each, find its first use from the top, including the intro, the TL;DR and the headings. The explanation belongs there. If it does not fit, describe the thing in plain words there and introduce the term later.
- Go through every "all", "only", "always", "confirmed" and "the cause", and find the measurement behind it. Narrow the sentence to what was measured.
- Compare every number between the text, the tables and the charts.
- Every expectation gets an answer in Actual.
- What others told us, such as a cloud provider, is summarized without leaving out a part that changes the meaning, and without adding conclusions.

## 4. Review

- Get one review from somebody who does not know the experiment, a person or a fresh agent. Ask where they got lost, not only what is wrong.
- Check each finding against the data before changing the post.
- For a comment that asks for more detail, add at most one sentence, and only if the reader cannot follow the post without it. Otherwise answer in the thread.
- Read the post once from start to end after the last change, because single fixes break the red line.
- Build the blog with `make build` in `chaos-days/`.

## Common mistakes

| Mistake | Instead |
|---|---|
| The post follows the investigation day by day | Follow the red line and drop the detours |
| The same explanation in the TL;DR, a section and the conclusion | Explain it once, where the reader needs it |
| "See below" or a term that is defined later | Move the explanation to the first use |
| A list of every measurement | The one chart or table that shows the difference |
| A side finding with its own section | Leave it out, or give it one sentence |
| Expected rewritten to match the result | Keep the original expectation and answer it |

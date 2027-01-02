# AGENTS.md - zeebe-chaos

This repository has two parts: `go-chaos/`, the `zbchaos` fault-injection CLI used to run chaos
experiments against Zeebe, and `chaos-days/`, the write-ups of experiments run with it, published
as a Docusaurus blog at https://camunda.github.io/zeebe-chaos/.

---

## Repository layout

```
go-chaos/
  cmd/            # zbchaos CLI commands (cluster, terminate, disconnect, backup, stress, verify, ...)
  internal/       # chaos-experiment library, BPMN helpers, k8s manifests
  worker/         # load-generation workers used by experiments
  deploy/         # deployment manifests for experiment targets
  integration/    # integration tests
chaos-days/
  blog/<date>-<title>/index.md   # one experiment write-up per post
  templates/YYYY-MM-DD-template.md  # post skeleton
  newPost.sh                     # scaffolds a new post from the template
```

`go-chaos/` is built, tested, and released via `.github/workflows/go-ci.yml` and `release.yaml`
(see `go-chaos/README.md` for the `make build`/`make test`/`release.sh` commands). The blog is
built and published via `.github/workflows/buildChaosBlog.yml` and `publish-blog.yml`.

To start a new chaos-day post, run `./newPost.sh "<Title>"` from `chaos-days/`. It copies
`templates/YYYY-MM-DD-template.md` into `blog/<current-date>-<title>/index.md`, substituting the
date and title.

A post's frontmatter carries `layout`, `title`, `date`, `categories`, `tags`, and `authors` (one
name or a list). The body follows `# Chaos Day Summary`, a **TL;DR:** paragraph, `<!--truncate-->`
(everything above is the blog list preview), then one `## Chaos Experiment` section per experiment
with `### Expected` / `### Actual` subsections, a `## Found Bugs` section if the experiment uncovered
product bugs, and a `## Conclusion`.

---

## Behavior rules

### Feed sizing findings back into camunda-docs

When a chaos-day experiment changes a sizing or capacity recommendation — memory, disk, CPU
headroom, replica counts, timeouts under resource pressure, or similar — check whether
[camunda-docs's self-managed sizing guide](https://github.com/camunda/camunda-docs/blob/main/docs/components/best-practices/architecture/sizing-self-managed.md)
needs a matching update, and open a `camunda-docs` PR or issue referencing the chaos-day post.

### Distill durable findings into the sizing knowledge base

A blog post here is a narrative, point-in-time record of one experiment. When a finding is a
reusable, generalized fact worth outliving that single post — a sizing rule of thumb, a measured
threshold, a durable behavioral note — also add it to
[`team-reliability-testing`'s `knowledge/sizing/`](https://github.com/camunda/team-reliability-testing/tree/main/knowledge/sizing),
which is the durable home for such facts, and link back to the chaos-day post as the source
experiment.

### Writing a chaos-day post

We write these posts to share what we learn inside and outside Camunda, and to show how we test
reliability. Use the [`chaos-day-post`](.agents/skills/chaos-day-post/SKILL.md) skill to write,
revise or review a post. It has the steps and the parts of a post. The rules in short:

- **One red line.** A post answers one question. Tell it in the past tense: what we wanted to
  know, what we did, what we found, what the reader can do. Link to other causes and details instead
  of retelling them.
- **Write for a reader who was not there.** Explain a term where it is first used, and leave out the
  dates, names and measurements that the point does not need.
- **Takeaway first.** The TL;DR holds the findings with at most a few rounded numbers. Put the
  values that the reader needs to compare into small tables in the `### Actual` section and name the
  source once.
- **Say every fact once.** Define the workload, the statistics (for example whole run mean vs steady
  state) and terms where they are first used, then refer back. Do not repeat the same explanation in
  the TL;DR, the sections and the conclusion.
- **Keep calculations short.** Show a calculation once, with one value and one rounding per metric,
  and only when the reader needs it to follow the result. Prefer a diagram or a table over a block of
  numbers, and keep paragraphs to a few sentences.
- **Match the configuration details to the question.** If the result depends on the configuration, list
  for every cluster where it deviates from the shipped Camunda defaults, and link the configuration at
  a commit. Our load test setup is not the product default, and results measured with it can be
  skewed. If the result does not depend on it, one sentence is enough.

### Choose the model for agent work

Use a model from the mid or top tier, for example Sonnet or Opus, to write, review and fact-check.
Use the smallest tier, for example Haiku, only for a trivial task. It checks facts and numbers
weakly.

- **Set the model explicitly for a subagent.** A subagent that is started without a model setting
  usually uses the model of the agent that started it.
- **Review with another model.** When an agent reviews what another agent wrote, use a different
  model if one is available.

---

## Ownership

Owned by `@camunda/reliability-testing` (`.github/CODEOWNERS`).

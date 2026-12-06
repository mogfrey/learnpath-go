# Learning path builder (Go)

An entry for the Proxify **Go beyond your stack** challenge. The challenge brief
is kept as-is in [`PROXIFY_BRIEF.md`](PROXIFY_BRIEF.md).

**Stack: Go** (standard library only: `net/http`, `html/template`,
`encoding/json`, `embed`, `log/slog`). No frameworks, no database, no
JavaScript. The interface is one server-rendered HTML page.

## Run it locally

Requires Go 1.24 or newer.

```sh
go run ./cmd/learnpath            # http://127.0.0.1:8080
go run ./cmd/learnpath -addr 127.0.0.1:9000 -data /tmp/lp/state.json
```

State is saved to `data/state.json` (git-ignored). On first run, or after
**Load demo learner**, the app starts from a synthetic sample learner.

```sh
gofmt -l .        # should print nothing
go vet ./...
go test ./...
```

## The five capabilities on one page

| # | Capability | Where on the page |
|---|---|---|
| 1 | Skill profile | Name, years of experience, skills with levels, and a goal: a preset (role, project or new stack) or one you describe in your own words. Saved to the JSON file. |
| 2 | Gap analysis | **Already know** / **Still need** groups with counts and skill names; the next skill is marked *Next*. A disclosure shows each skill's need/have levels and the graph reason it is required, where you can **add** any skill from the graph or **remove**/add back any skill. |
| 3 | Learning path | *Your path to …*: a connected roadmap. The starting point and every milestone except the current one are compact rows (title plus one line of context) that expand for the task and success check. The current milestone is open, with one task, a success check and **Mark done**. |
| 4 | Progress check | The header shows *N of M done*, a bar with one filled segment per done step, and one **Start next step** button. Milestones carried over from another goal say so in their row. A **What changed** card appears only after skill or gap edits, not after goal switches. |
| 5 | AI adviser | Optional coaching tips added to steps, a with/without comparison, and simulated failure modes. Its status lives in its own section. |

### Describe your goal (no model needed)

Under the goal switcher, **Or describe your goal in your own words** opens a
text box. **Find matching skills** sends the text as a GET request and shows a
proposal. Nothing is saved at this point. The proposal lists skills from
`skills.json` whose names appear in the text. Each one has a checkbox and a
target level you can change, and you can add any other skill from the full
list. **Use this goal** saves the confirmed skills as your own goal. It
appears in the goal switcher next to the presets and is planned by the same
graph planner. Completions are stored by skill, so finished milestones that
still apply stay done.

The matching is plain Go code in `internal/learning/match.go`, and no AI
model is involved:

- It is case-insensitive and matches whole words only, with an optional
  plural "s". The longest name wins, so "Azure DevOps" is not also matched as
  "Azure" and "DevOps".
- A short alias list covers spellings such as `k8s`, `postgres`, `gcp` and
  `react`. Every alias points to an existing skill, and a test checks this.
  "Go" counts only next to words like *learn*, *in*, *API* or *service*, or
  when written "Go" mid-sentence.
- A skill in a sentence that reads like existing knowledge ("I use Docker
  daily", "coming from C#") is listed but not ticked. So are names that are
  also everyday words (*Design*, *Mobile*).
- Words like *basics* or *expert* suggest a level for the whole sentence.
  Otherwise the suggested level is intermediate.

Limits: it only knows names in the graph and the alias list. It does not
understand negation ("not Java"), synonyms such as "CI/CD" or "infrastructure
as code", or role names such as "platform engineer". When nothing matches,
you pick skills from the full list. Nothing is ever invented. The server
checks the text length (1-300 characters), every skill ID and level, the
number of skills (at most 8) and the form size.

### How decisions are made (no AI involved)

- **Gap:** each goal target is required at its level. Each ancestor of a
  target in `skills.json` is required at beginner level (Kubernetes sits under
  DevOps, so DevOps is a prerequisite). A requirement is met when the declared
  or earned level is high enough.
- **Order:** the goal's target order, with each target's graph ancestors placed
  before it. A step is *locked* until its ancestor steps are done.
- **Progress:** completions are stored by skill, not by step number. When the
  goal or skills change, the path is rebuilt and earlier completions are
  credited wherever they still apply. This holds for preset and custom goals
  alike. Completions that no longer apply stay in history and count again if
  a later goal needs them.

### The AI adviser, honestly

The adviser is an interface (`internal/adviser`). `adviser.Consult` wraps every
call with a timeout, panic recovery, and validation. Tips for skills that are
not in the request are dropped, duplicates and empty text are removed, and long
text is truncated. The adviser can add text but can never change the gap, the
order or a pass check.

**No real model is connected in this version.** The modes are:

| Mode | What it does |
|---|---|
| Off | Graph-only plan. |
| Demo adviser | `adviser.Fixture`: hand-written rules in Go produce tips (for example, Docker → Kubernetes). Labelled *SIMULATED: fixture text, no model called*. |
| Simulate AI service failure | `adviser.Outage` returns a 503-style error. |
| Simulate AI timeout | The fixture answers after the 1.5 s limit, so the timeout path runs. |

On failure, a red panel shows the error and the next step from the skill graph,
with its exercise and pass check. Nothing else on the page changes.

## Demo script (hero scenario)

1. Click **Load demo learner**. The sample learner knows Docker, Linux, Git and
   Bash, and the goal is *Run my containers on Kubernetes*.
2. Gap: Kubernetes is missing, and DevOps is pulled in as its graph parent.
   Kubernetes is locked behind DevOps.
3. Complete **DevOps** (*Map how your Docker app gets to production*): enter
   evidence, tick the success check, then **Mark done**.
   The page shows *Next: Kubernetes*.
4. Change the goal to **Platform engineer**. DevOps stays completed in the
   roadmap, marked *carried over from Run my containers on Kubernetes*.
   Progress shows 1 of 6 done.
5. Open **Or describe your goal in your own words** and type *I use Docker
   daily and want to run it on K8s with Terraform*. Kubernetes and Terraform
   are ticked and Docker is not. Confirm: DevOps is still done, 1 of 3.
6. Switch the AI mode to **Simulate AI service failure**. The red panel appears,
   and the plan and graph-based next step stay in place.

## Layout

```
assets.go                 embeds skills.json (unmodified)
cmd/learnpath/            main: flags, http.Server, graceful shutdown
internal/skills/          graph parsing and validation, ancestors
internal/learning/        profile, goals, custom goals, matcher, gap, path, completion
internal/adviser/         Adviser interface, Consult guard, simulated providers
internal/store/           JSON file store (atomic write)
internal/web/             handlers, html/template page, CSS
```

## Limits

Single learner, local use only. There is no authentication and no CSRF
protection, so the server binds to `127.0.0.1` by default. The three preset
goals are a small hand-written synthetic catalog. One custom goal is kept at a
time; describing a new one replaces it. Skills in a custom goal without a
hand-written exercise get a generic, labelled one. See `.worklog/README.md`
for decisions and next steps.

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
| 1 | Skill profile | Name, years of experience, skills with levels, and a goal (role, project or new stack). Saved to the JSON file. |
| 2 | Gap analysis | **Already know** / **Still need** groups with counts and skill names; the next skill is marked *Next*. A disclosure shows each skill's need/have levels and the graph reason it is required, where you can **add** any skill from the graph or **remove**/add back any skill. |
| 3 | Learning path | Ordered milestones titled by a concrete outcome (for example *Map how your Docker app gets to production*), each with one practical task and a success check (pass check). The skill and levels are shown second. |
| 4 | Progress check | Mark a step done (confirm the pass check, give evidence). Shows what is next, and **What changed** after a goal or skill change. |
| 5 | AI adviser | Optional coaching tips added to steps, a with/without comparison, and simulated failure modes. |

### How decisions are made (no AI involved)

- **Gap:** each goal target is required at its level. Each ancestor of a
  target in `skills.json` is required at beginner level (Kubernetes sits under
  DevOps, so DevOps is a prerequisite). A requirement is met when the declared
  or earned level is high enough.
- **Order:** the goal's target order, with each target's graph ancestors placed
  before it. A step is *locked* until its ancestor steps are done.
- **Progress:** completions are stored by skill, not by step number. When the
  goal or skills change, the path is rebuilt and earlier completions are
  credited wherever they still apply. Completions that no longer apply stay in
  history and count again if a later goal needs them.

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
4. Change the goal to **Platform engineer**. *What changed* credits DevOps from
   earlier work and lists the new steps. Progress shows 1 of 6.
5. Switch the AI mode to **Simulate AI service failure**. The red panel appears,
   and the plan and graph-based next step stay in place.

## Layout

```
assets.go                 embeds skills.json (unmodified)
cmd/learnpath/            main: flags, http.Server, graceful shutdown
internal/skills/          graph parsing and validation, ancestors
internal/learning/        profile, goals, gap, path, completion, replan diff
internal/adviser/         Adviser interface, Consult guard, simulated providers
internal/store/           JSON file store (atomic write)
internal/web/             handlers, html/template page, CSS
```

## Limits

Single learner, local use only. There is no authentication and no CSRF
protection, so the server binds to `127.0.0.1` by default. The three goals are
a small hand-written synthetic catalog. See `.worklog/README.md` for decisions
and next steps.

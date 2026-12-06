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
**Load demo learner** (under the side column), the app starts from a
synthetic sample learner.

```sh
gofmt -l .        # should print nothing
go vet ./...
go test ./...
```

## The five capabilities on one page

The page follows the chosen LearnPath design (D12): a top bar, the goal with a
progress ring, a *know → still to learn → do next* snapshot, the path beside
a Progress / On your record column, then the Skills gap, Profile and AI
adviser panels. Every value on it is computed from the saved state, and every
control is a plain HTML form (no JavaScript).

| # | Capability | Where on the page |
|---|---|---|
| 1 | Skill profile | **You already know** chips (declared levels, plus skills *earned* by completions); **Edit** toggles skills in or out, or adds any skill. The **Profile** panel edits name, years and each skill's level in place. **Change goal** picks a preset (role, project or new stack) or one you describe in your own words. Saved to the JSON file. |
| 2 | Gap analysis | **Still to learn · N** in the snapshot, next skill marked *Next*. The **Skills gap** panel lists what already meets the goal and a table with a have/need level meter and the graph reason for each skill, where you can **add** any skill from the graph or **remove**/add back any skill. |
| 3 | Learning path | *Your path to …*: a rail from the starting point (what your profile covers) to the goal flag. The current milestone (*Now*) is open with what it builds on, one task, a success check and **Mark done**; the others are compact rows that expand. |
| 4 | Progress check | The ring shows the rounded % and *N of M milestones*; **Do next** links to the current step. The side column has a segment bar, Completed / Remaining / Carried over, and **On your record** (all completed work, newest first). Milestones carried over from another goal are badged. A **What changed** card appears only after skill or gap edits. |
| 5 | AI adviser | Optional tips (violet) in the current step, a with/without comparison and simulated failure modes. The top-bar **Simulated · AI tips** switch flips between the fixture adviser and the simulated outage; with the adviser off, the current step offers **Stuck? Get an AI tip**. Opt-in live Claude tips on an explicit button press in the AI panel. |

Fonts are named (Fraunces, IBM Plex) but never downloaded; without them
installed the page uses system serif, sans and mono fonts.

### Describe your goal (no model needed)

**Change goal** under the goal title opens a text box and the goal chips.
**Find matching skills** sends the text as a GET request and shows a
proposal. Nothing is saved at this point. The proposal lists skills from
`skills.json` whose names appear in the text. Each one has a checkbox and a
target level you can change, and you can add any other skill from the full
list. **Use this goal** saves the confirmed skills as your own goal. It
appears as a goal chip next to the presets and is planned by the same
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

**No real model is connected by default.** The simulated modes are:

| Mode | What it does |
|---|---|
| Off | Graph-only plan. |
| Demo adviser | `adviser.Fixture`: hand-written rules in Go produce tips (for example, Docker → Kubernetes). Labelled *SIMULATED: fixture text, no model called*. |
| Simulate AI service failure | `adviser.Outage` returns a 503-style error. |
| Simulate AI timeout | The fixture answers after the 1.5 s limit, so the timeout path runs. |

On failure, the AI panel shows the error and the next step from the skill
graph, with its exercise and pass check, and the current step says *AI tips
are unavailable right now*. Nothing else on the page changes.

### Optional live Claude tips (off by default)

Judges and reviewers do not need this: without the variables below the app
makes no network calls, the button is not shown, and every mode above works
offline. The tests never call an external service either; they use stub advisers and
an `httptest` server.

To switch it on, load `ANTHROPIC_API_KEY` into the current shell from your
secret manager, then start the server (use a model your key can access):

```sh
LEARNPATH_LIVE_AI=1 LEARNPATH_CLAUDE_MODEL="your-model-id" \
  go run ./cmd/learnpath
```

If `LEARNPATH_LIVE_AI` is not exactly `1`, the key is not read. If the key or
model is missing, the server logs which variable is missing (never its value)
and runs with the simulated modes only. Live AI also requires a loopback
listen address (the default); do not expose this app to the network.

- **When it runs:** only when you press **Get live Claude tips** in the AI
  adviser section. That is a same-origin POST to `/ai/live`. Page loads,
  profile, gap and goal edits and AI mode switches never call it. There are no
  retries and no background calls, and one live request runs at a time.
- **What is sent:** one request to `POST https://api.anthropic.com/v1/messages`
  (`anthropic-version: 2026-10-21`, `Authorization: Bearer`, no tools,
  `max_tokens` 700). The payload has the names of your profile skills from
  `skills.json` with a coarse level (at most 12), and the skill name and
  hand-written task of each unfinished step (at most 6), numbered 1..n.
  Every field is capped at 300 characters. It never contains your name,
  years of experience, goal text or skill IDs. The endpoint is fixed in code,
  and redirects are not followed.
- **What comes back:** the model must answer with JSON only:
  `{"summary": ..., "tips": [{"step": n, "text": ...}]}`. Step numbers are
  mapped back to the steps that were sent. `adviser.Consult` then drops tips
  for any other step, duplicates and empty text, and truncates long text, as
  for the simulated adviser.
- **Failure handling:** the call has an 8 s limit (inside the server's 15 s
  write timeout), and the answer is read up to 64 KB. A 429, a 5xx or 529, a
  rejected key, any other non-200 status, a redirect, malformed or extra JSON,
  empty or truncated (`max_tokens`) output, a refusal or a timeout each shows
  the failure panel with a fixed message and the graph fallback. Response bodies
  and the key are never logged or shown.
- **Labels:** a live answer says *LIVE: answer from Claude API (model)*, and
  its tips say *(live Claude)*. Simulated output keeps its *SIMULATED* label.
- **Nothing is saved:** the answer is rendered once in the POST response.
  The plan, progress, goal and AI mode do not change. The next page load
  shows your stored mode again, so seeing new live tips needs another press.

Limits: the live path was tested only against stubs. No real API call was
made while building it. Reloading the result page asks the browser to resend
the POST, which would make one more call. Other forms still have no CSRF
protection (see Limits below).

## Demo script (hero scenario)

1. Click **Load demo learner**. The sample learner knows Docker, Linux, Git and
   Bash, and the goal is *Run my containers on Kubernetes*.
2. Gap: Kubernetes is missing, and DevOps is pulled in as its graph parent.
   Kubernetes is locked behind DevOps.
3. Complete **DevOps** (*Map how your Docker app gets to production*): enter
   evidence, tick the success check, then **Mark done**.
   The page shows *Next: Kubernetes* and the ring shows 50%.
4. **Change goal** → the **Platform engineer** chip. DevOps stays completed
   on the path, badged *Carried over*. Progress shows 1 of 6 milestones.
5. **Change goal** again and type *I use Docker daily and want to run it on
   K8s with Terraform*. Kubernetes and Terraform are ticked and Docker is not.
   Confirm: DevOps is still done, 1 of 3.
6. Flip the top-bar **AI tips** switch off (simulated outage). The current
   step says AI tips are unavailable, the AI panel shows the error and the
   graph fallback, and the plan stays in place.

## Layout

```
assets.go                 embeds skills.json (unmodified)
cmd/learnpath/            main: flags, http.Server, graceful shutdown
internal/skills/          graph parsing and validation, ancestors
internal/learning/        profile, goals, custom goals, matcher, gap, path, completion
internal/adviser/         Adviser interface, Consult guard, simulated providers,
                          opt-in Claude Messages API provider
internal/store/           JSON file store (atomic write)
internal/web/             handlers, html/template page, CSS
```

## Limits

Single learner, local use only. There is no authentication, and only the
live adviser route checks that a post is same-origin, so the server binds to
`127.0.0.1` by default. The three preset
goals are a small hand-written synthetic catalog. One custom goal is kept at a
time; describing a new one replaces it. Skills in a custom goal without a
hand-written exercise get a generic, labelled one. See `.worklog/README.md`
for decisions and next steps.

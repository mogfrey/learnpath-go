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
**Reset sample learner** (in the account menu under the avatar), the app
starts from a synthetic *Sample learner* who knows Docker, Linux, Git and
Bash, with the goal *Run my containers on Kubernetes*. The first-visit note
offers **Use the sample** or **Make my own**. The latter clears the untouched
sample profile and opens a blank goal dialog and starting point; the sample goal remains until
changed. Once the sample is kept or the state changes, a stale make-own
submission cannot clear it.

Nothing needs a model. Exercises come from the offline catalog and tips from
simulated Go fixture text unless you opt in to local Ollama (see below).
```sh
gofmt -l .        # should print nothing
go vet ./...
go test ./...
```
## The five capabilities on one page
One server-rendered page (D12): the goal heading, a **Starting point** card,
the goal's skill readiness, then **Your roadmap**. Less-used views (learning
record, how tips work) are folds below it and in the account menu. Every value
is computed from the saved state, and every control is a plain HTML form.
| # | Capability | Where on the page |
|---|---|---|
| 1 | Skill profile | **Starting point · name · years** with the declared skills. **Describe or edit** takes a sentence about your experience, **Suggest skills** proposes skills and levels, and nothing is saved until **Confirm and save**. *Edit all skills* in the account menu edits every level. Saved to the JSON file. |
| 2 | Gap analysis | *N of M skills ready*, with a chip per required skill (known, partly there, not started, or marked **earned** by a finished milestone). **Details** lists the graph reason for each skill and lets you **Remove**, **Add back** or **Add to this goal**. |
| 3 | Learning path | **Your roadmap**: skills you already cover need no milestone, then one milestone per gap in prerequisite order. The current one is open with why it is needed, one task, an evidence check and **Finish milestone**; the others are rows that expand. |
| 4 | Progress check | Beside the roadmap heading: *N of M milestones done* and a compact native progress bar labelled by that text (empty at 0, full when the goal is reached). When the goal needs no milestones it says *Already ready · no milestones needed* with a full bar. Finished milestones carried over from another goal are badged; the **Learning record** lists all completed work. |
| 5 | AI adviser | **Get a tip** on the current milestone adds coaching text only. By default it is simulated Go fixture text, labelled *simulated*; the account menu's *AI tips available* switch previews the outage fallback. Optional live tips and **Generate another exercise** use local Ollama only when configured. |

**Evidence is self-confirmed.** Finishing a milestone records the learner's own
evidence text and their tick that the check passed. LearnPath does not test or
certify the skill; "earned" means "finished a milestone with self-reported
evidence", and it can be undone with **Mark not done**.

**Download your record.** Once a milestone is finished, the **Learning record**
fold offers **Download record (Markdown)** (`GET /record.md`). The browser saves
`learnpath-record-YYYY-MM-DD.md`; nothing is uploaded, linked or shared. For each
finished milestone, oldest first, the file holds the skill and level reached, the
goal it was finished under, the date, and the learner's evidence note, escaped so
it cannot become a link, image, HTML or heading. It leaves out the name and
years, unfinished milestones, AI tips, unused generated drafts and settings, and says at
the top that the work is self-checked, not certified. The page describes the download and exclusions next to the button. Downloading changes no saved state.
Fraunces and IBM Plex load from Google Fonts; system fonts are the fallback.
### Describe your goal (no model needed)
Clicking the goal title opens *What do you want to be able to do?*, with a
path preview. Preset goal chips preview without saving; **Build my roadmap**
saves the chosen goal.
**Match my words to skills** sends the text as a GET request and shows a
proposal. Nothing is saved at this point. The proposal lists skills from
`skills.json` whose names appear in the text. Each one has a checkbox and a
target level you can change, and you can add any other skill from the full
list. **Build my roadmap** saves the confirmed skills as your own goal. It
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

## Exercises: offline catalog for all 100 skills

Every milestone shows a built-in exercise: an outcome, a task and a pass
check. They come from an immutable `learning.Catalog` that `main` loads once
and injects with `web.WithCatalog`; the planner (`learning.PlanWith`) only
copies the text onto steps, so exercises never change the gap, order or
completion.

- **Source:** `skills.enriched.json` at the repository root, embedded with
  `//go:embed skills*.json`. It is a JSON array with exactly the same `id`,
  `name` and `parent_id` values, in the same order, as `skills.json`, plus one
  `"exercise": {"outcome", "task", "pass_check"}` per node. Unknown fields,
  empty or over-long text and any mismatch with the graph are rejected.
  `skills.json` itself stays byte-for-byte unchanged (a test pins its SHA-256).
- **Who wrote it:** the exercise text is authored by ChatGPT in a separate
  conversation run by the project owner; Claude Code wrote the loader,
  validation, tests and wiring, and did not write replacement exercises.
- **Missing file:** the build still works. The server logs
  `OFFLINE EXERCISE CATALOG MISSING` and uses the 14 hand-written starter
  exercises, with a labelled generic exercise for other skills. The artifact
  tests print `NOT PRESENT` and skip (`go test -v .` shows it).
- **Bad file:** the server refuses to start and names the problem.
- A skill outside the catalog (a graph extension) gets the generic exercise,
  labelled *generic*, never *generated*.

**Shipped:** the ChatGPT-authored file is in this repository and embedded, so
the provenance and completeness tests run (they do not skip) and startup logs
`offline exercise catalog loaded ... exercises=100`. Do not hand-edit it (D20).
"Verified" here means it passed this structural validation and was reviewed by
the owner; the tests do not judge the teaching quality of all 100 texts.

### Mini-task checklists (separate asset)

Each built-in exercise can be split into three checkable mini-tasks
(*setup*, *build*, *verify*). They come from `skills.checklists.json`, a
separate ChatGPT-authored file: the same 100 rows as `skills.enriched.json`,
in the same order and with byte-identical exercise text, plus one
`exercise.mini_tasks` array of `{id, text}`. `skills.enriched.json` and
`skills.json` are not edited (tests pin their SHA-256 and compare tracked
files with Git `HEAD`).

- **Validation** (`learning.ParseChecklists`): the enriched file is checked
  first; then every row must repeat it exactly, IDs must be `setup`, `build`,
  `verify` in that order, each text 20-240 characters with no control
  characters, and no text may repeat another (ignoring case and
  punctuation). Unknown fields are rejected. A present but invalid file, or a
  checklist file without `skills.enriched.json`, stops the server. If the file
  is absent, milestones show no checklist and finish as before. Nothing is ever
  generated to fill a gap; starter, generic and AI-generated exercises have
  no mini-tasks.
- **On the page:** only a milestone that can be worked on now shows its
  checklist, inside its open exercise and finish form: native checkboxes
  labelled by the task text, one count (*0 of 3 done*) in the legend, and
  **Save ticks** after **Finish milestone** (so Enter in the evidence field
  still finishes). Finished, locked and closed milestones show none. The
  evidence check is unchanged and separate. Ticks never move readiness or the
  milestone count.
- **Saving:** **Save ticks** (`POST /steps/{id}/checklist`) and **Finish
  milestone** send the ticked boxes, the level and the exercise variant the
  page showed. Both refuse cross-site posts. A form for another level or
  exercise (a stale tab) is refused with no change. Ticks are stored in the
  state file per skill, level and exercise variant (a hash of the exercise
  and its mini-tasks), so they survive reloads, restarts and goal switches to
  the same milestone. A goal that needs another level starts a fresh
  checklist. Saving the same ticks again writes nothing new, and you can
  untick until you finish.
- **Finishing** a milestone whose built-in exercise has a checklist needs all
  three ticked, plus the evidence and its confirmation. With fewer, it is
  refused and the ticks sent are kept. Milestones finished earlier stay
  finished; they are never re-checked.
- **Generated alternatives** have no checklist and do not inherit the
  built-in one. Previewing, declining or using one leaves the built-in ticks
  saved, and the card says so. A used alternative finishes on its evidence
  check alone, as before. That is the limit of the optional AI path.

### Generate another exercise (optional, local Ollama)

With the Ollama settings below, the current milestone also shows **Generate
another exercise**, separate from **Get a tip**. Nothing is generated on page
load. Pressing it sends one same-origin POST; the app sends local Ollama the
goal title, for a custom goal the learner's confirmed goal words (in their own
JSON field, as background only), the skill, its from/to level, the skills it
builds on, declared skill names with coarse levels, the built-in exercise and
any alternative already chosen for this step (no name, years, evidence or IDs).
It asks for JSON `{deliverable, outcome, task, pass_check}`: first a new
deliverable (a file the learner produces), then a materially different task
that names it, not a rewording. The answer is treated as data: unknown fields,
extra text, empty or over-long fields (120/600/400/80 characters) and control
characters are rejected, and the page shows it escaped.

**Repeats are not offered.** A draft is refused, with *No different exercise
this time*, when its task is the same as the exercise the learner has after
normalising case and punctuation, its content words are very near (Dice ≥ 0.8),
or it names that exercise's output file (such as `summary.csv`; conventional
names like `main.py` and technology names like `Node.js` do not count). The
check is deliberately conservative: a new exercise on the same topic (CSV,
expenses, categories) passes. There is no automatic retry; one press is one
model call, and **Try again** asks once more (exercise generation uses
temperature 0.7 so a retry can differ; tips stay at 0). When the draft names a
deliverable that its own task or pass check mentions, the card adds *What's
different: Produces X instead of Y*, from the file names in the two texts only;
otherwise no comparison is claimed.

The draft appears under the built-in exercise, labelled *Generated
alternative · local Ollama (model) · not saved*, with **Use this exercise** or
**Keep the built-in exercise**. The draft is held in server memory and the
redirect carries only a token, so reloading shows the same draft without a
new model call. **Use** saves it for this goal, skill and level only; other
goals keep their own exercise, and **Use the built-in exercise again**
reverts. Finishing the milestone works exactly as before. If the model is
down, times out or answers badly, the card says so and that the offline
catalog exercise is still available; saved progress and the roadmap are not
touched. This covers the original graph skills; it is not a way to plan
arbitrary unlisted skills.

**Fixed catalog vs. arbitrary topics.** Built-in exercises exist for exactly the
100 skills in `skills.json`. A goal in your own words is matched to those
skills; a topic outside the graph gets no milestone of its own. A generated
alternative is a draft for one of those skills, not a new skill or step.

On 8 December 2026, real Qwen3 4B was asked five times for the Python
milestone of *Automate expense reports with Python* (built-in: group expenses
by category into `summary.csv`). With the earlier prompt it had returned
almost the same CSV-by-category task. With this prompt every draft had a
different deliverable (a recurring-expense report, budget-overrun flags, an
interactive expense logger, an `overspend_report.txt` filter), and three of
five named a file, so they showed *What's different*. None was refused as a
repeat. Accepting one, finishing the milestone and downloading the record left
state as expected. That is a small sample, not a guarantee.

### Optional local Ollama tips (off by default)

With Ollama already running locally and `qwen3:4b` installed, start the app with:

```sh
LEARNPATH_LIVE_AI=1 LEARNPATH_OLLAMA_URL=http://127.0.0.1:18434 \
  LEARNPATH_OLLAMA_MODEL=qwen3:4b go run ./cmd/learnpath
```

All three settings are required. The app must also listen on a literal loopback
address. A live call happens only when **Get live local Ollama tips** is pressed.
There is no paid-provider fallback. The app posts to the configured loopback
`/api/chat` endpoint, with streaming and thinking disabled and JSON output
requested. It sends bounded skill names and tasks, not the learner's name,
free-text goal, experience or skill IDs. No credentials are sent; proxies and
redirects are disabled. The response is capped at 64 KB and generation at 600
tokens. The deadline is 120 seconds, with a 135-second HTTP write timeout for
CPU inference. Only one live request runs at a time.

The graph determines the curriculum, order and pass checks. Validated AI tips are
transient and labelled with their provider; errors show the graph fallback.
Reloading a live result may resubmit the request. The local provider passed tests with in-process stubs and a live Qwen3 4B
request through the Go app. That request returned two tips and left the
learner state unchanged. A separate unavailable-endpoint check also preserved
the roadmap and learner state. For demos, start with a cluster-accessible image
or load your local image into the cluster before deploying.

## Demo script (hero scenario)

1. Start fresh (or **Reset sample learner** in the account menu). The
   synthetic sample learner knows Docker, Linux, Git and Bash; the goal is
   *Run my containers on Kubernetes*.
2. Gap: *2 of 4 skills ready*. Kubernetes is missing and DevOps is pulled in as
   its graph parent, so the roadmap is DevOps, then Kubernetes (locked).
3. On **DevOps** (*Map how your Docker app gets to production*), tick all three mini-tasks, enter
   evidence, tick *The check above passed*, then **Finish milestone**. The bar
   shows 1 of 2, the readiness becomes 3 of 4 and the DevOps chip is *earned*.
4. Click the goal title, pick **Platform engineer** and **Build my roadmap**.
   DevOps stays done, badged *Carried over*: 1 of 6 milestones.
5. Click the goal title again and type *I use Docker daily and want to run it
   on K8s with Terraform*, then **Match my words to skills**. Kubernetes and
   Terraform are ticked and Docker is not. **Build my roadmap**: DevOps is
   still done.
6. In the account menu, turn *AI tips available* off (simulated outage) and
   press **Get a tip**. The card says the tip failed, and the task, evidence
   check and progress stay in place.

## Layout

```
assets.go                 embeds skills.json (unmodified) and, when present,
                          skills.enriched.json (offline exercise catalog) and
                          skills.checklists.json (its mini-task checklists)
cmd/learnpath/            main: flags, http.Server, graceful shutdown
internal/skills/          graph parsing and validation, ancestors
internal/learning/        profile, goals, custom goals, matcher, gap, path, completion,
                          exercise catalog loader and validation
internal/adviser/         Adviser interface, Consult guard, simulated providers,
                          opt-in local Ollama provider (tips and alternative exercises)
internal/store/           JSON file store (atomic write)
internal/web/             handlers, html/template page, CSS
```

## Limits

Single learner, local use only. There is no authentication. Only the live
adviser, alternative-exercise, checklist and finish-milestone routes check
that a post is same-origin, so the server binds to `127.0.0.1` by default. The three preset
goals are a small hand-written synthetic catalog. One custom goal is kept at a
time; describing a new one replaces it. Without the offline catalog, skills
outside the 14 hand-written exercises get a generic, labelled one. See `.worklog/README.md`
for decisions and next steps.

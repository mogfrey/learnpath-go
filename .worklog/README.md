# Work log
Record the decisions that shaped your solution, and why you made them. Pick real choices you had to weigh, not every small step. Judges and reviewers read this alongside your code, demo and agent files.
Keep it short: a few lines per field is enough. Don't put your name or other personal details in this file.
## Linking decisions to your git history
Every decision must be traceable in your commits. Follow these three rules:
1. **Give each decision an ID**: `D1`, `D2`, `D3`, and so on, in the order you make them.
2. **Log it when you make it.** Add the entry to this file in the same commit as the first code that carries the decision out, or in an earlier commit. Don't write the log at the end.
3. **Tag every commit that carries the decision out** with a trailer on the last line of the commit message:
   ```
   Add retry wrapper for outbound HTTP calls
   Decision: D4
   ```

   A commit that carries out more than one decision gets one trailer line per decision.

Don't squash, rebase or force-push your history, because that removes the link between this log and your code.

Check your links before you submit:

```
git log --grep="Decision: D4" --oneline
git log --oneline -- .worklog/README.md
```

The first command should list the commits for that decision. The second should show this file growing over the five days, not appearing in one commit at the end.

History note: D15–D29 are carried by the release commit, with trailers. Some decision notes originated in private working copies; this log does not claim earlier public commits for them.  The first three local checkpoints include decision entries but omit their commit-message trailers. The references below identify where the work first appears in the preserved history; they do not imply that a trailer was present. Use decision trailers for subsequent implementation commits.

## About your build

| | |
|---|---|
| Stack you built in | Go (standard library only) |
| Interface (API, CLI, UI, other) | UI: one server-rendered HTML page (`html/template`, plain CSS) |
| Coding agent(s) and model(s) | Claude Code (Claude Opus 5.5) for the main Go implementation; OpenAI Codex (GPT-6.1 Terra for local-adviser finishing and tests) after Claude Code reached its turn limit. ChatGPT authored the offline exercise text (`skills.enriched.json`, D20) in a separate conversation; Claude Code integrated it. |
| LLM used in the agent feature | Simulated fixture by default (D4); opt-in Qwen3 4B via local Ollama for live tips. The skill graph owns the curriculum. |
| Extensions built, if any | None yet |

## Decisions

Copy the block below once per decision.

### D1. Title of the decision
- **When:** day 1, 2, 3, 4 or 5
- **Area:** for example architecture, data, testing, tooling, interface, agent setup
- **Context:** what problem or question you faced
- **Options considered:** the alternatives you weighed, at least two
- **Choice:** what you went with
- **Why:** the reasons, including trade-offs you accepted
- **Agent's role:** what you asked your coding agent to do here, and where you steered, corrected or overruled it
- **Commits:** short hashes of the commits tagged `Decision: D1`, filled in as you go
- **Looking back:** would you decide the same way? What would you change with more time?

---

Entries below put **When** with **Area** and **Commits** with **Looking back** on one line each, to keep this file under 200 lines.

### D1. Go standard library and one server-rendered page
- **When:** 2026-12-06, first build session · **Area:** architecture, interface
- **Context:** Go is my Medium-tier stack. Judges score how idiomatic the code is, and the demo has to show all five capabilities.
- **Options considered:** a JSON API with a JS frontend; a Go web framework; stdlib `net/http` and `html/template` with plain forms.
- **Choice:** stdlib only. Go 1.22+ `ServeMux` patterns, POST-redirect-GET forms, and templates and CSS embedded with `embed`.
- **Why:** less to learn and nothing outside Go to judge, and the binary is self-contained. Trade-off: full page reloads and no client-side interactivity.
- **Agent's role:** I set the constraints (Go, stdlib, one screen). The agent proposed the package layout and wrote the code.
- **Commits:** First recorded in `417a321` (no decision trailer). **Looking back:** to be filled in.
### D2. Graph parents are prerequisites; goals are a small hand-written catalog
- **When:** 2026-12-06, first build session · **Area:** data, domain logic
- **Context:** `skills.json` has only `parent_id` links, with no goals or required levels, so the gap analysis needs a rule that starts from the graph.
- **Options considered:** treat only goal skills as required; also require every graph ancestor; let an LLM infer requirements.
- **Choice:** goal targets at their level, plus every ancestor at beginner level, in goal order with ancestors first. There are three synthetic goals (stack, role, project). Each requirement lists the reasons it is required.
- **Why:** the result is deterministic and easy to explain ("Kubernetes sits under DevOps"), and it orders steps. Trade-off: some parents in the graph are categories (Kotlin under Android), so the rule is coarse. The learner can remove any skill.
- **Agent's role:** the agent proposed the rule and the catalog. Exercises for every catalog skill are hand-written, and a test enforces this.
- **Commits:** First recorded in `417a321` (no decision trailer). **Looking back:** to be filled in.
### D3. Completions are keyed by skill, not by step
- **When:** 2026-12-06, first build session · **Area:** data, progress
- **Context:** the hero scenario changes the goal after a step is done, and the earned progress has to survive.
- **Options considered:** store progress per path step (lost on replan); store completions per skill with an earned level, and rebuild the path every time.
- **Choice:** per-skill completions with evidence and the goal they were earned under. The path is rebuilt from the profile, and `learning.Diff` explains what was credited, added or dropped. Steps are locked until their graph ancestors are done.
- **Why:** replanning is a pure function, and completed work is never deleted by a goal change. Trade-off: the pass check is self-confirmed with an evidence note, not verified automatically.
- **Agent's role:** implemented together with the hero-scenario tests (`TestReplanKeepsEarnedProgress`, `TestHeroFlow`).
- **Commits:** First recorded in `417a321` (no decision trailer). **Looking back:** to be filled in.
### D4. Bounded optional adviser; simulated only in this version
- **When:** 2026-12-06, first build session · **Area:** agent feature
- **Context:** the agent feature is scored, including what happens when the LLM fails. This build must not call a paid API.
- **Options considered:** let the LLM build the path; let the LLM only add text to a deterministic path; ship a real provider adapter now.
- **Choice:** an `Adviser` interface behind `Consult`. Consult enforces a timeout, recovers from panics, keeps only tips for skills in the request, and truncates long text. The providers are a fixture, a simulated outage and a simulated timeout, all labelled SIMULATED in the UI. On failure, a red panel shows the graph-based next step.
- **Why:** AI can never break the plan, and the failure path can be demoed and tested offline. Trade-off: the "with AI" content is canned fixture text, not real model output.
- **Agent's role:** I asked for honest labelling and no real calls. The agent decided not to write an untested real adapter in this session.
- **Commits:** First recorded in `417a321` (no decision trailer). **Looking back:** to be filled in.
### D5. One JSON file with atomic writes for persistence
- **When:** 2026-12-06, first build session · **Area:** data
- **Context:** the profile and progress have to persist, and the brief needs no database service.
- **Options considered:** SQLite (needs cgo or a third-party driver); in-memory only; a JSON file.
- **Choice:** `internal/store` writes a temp file and renames it into place under a mutex. A corrupt file is an error, not silently reset.
- **Why:** stdlib only and easy to inspect. Trade-off: single learner, single process.
- **Agent's role:** implemented it with tests for first run, rollback on error and corrupt files.
- **Commits:** First recorded in `417a321` (no decision trailer). **Looking back:** to be filled in.
### D6. Dashboard layout led by the goal and the next step
- **When:** 2026-12-06, UI polish session · **Area:** interface
- **Context:** the first page was a plain stack of numbered sections. For a demo recording, the goal and the next action should come first, and progress should be easy to read at a glance.
- **Options considered:** restyle the existing sections in place; add a JS/CSS framework; restructure the template into a dashboard with plain CSS.
- **Choice:** a template-and-CSS-only restructure: a navy header with the goal, the goal switcher and a progress card (rounded-down %, one segment per step); an "Up next" card; a connected roadmap with text states Completed / Up next / Upcoming; have-vs-need level meters in the gap; and a sidebar with the profile, the AI panel and the history. Simulated AI output sits in a dashed amber "sample" callout. Failures use a red callout with the graph fallback.
- **Why:** no new dependencies, routes, state or core logic. The one Go addition is a `pct` template helper. States are always written as text, never shown by colour alone. Trade-off: steps other than the next one keep their exercise and form inside `<details>` to keep the page compact.
- **Agent's role:** I set the visual direction and constraints. The agent wrote the template, CSS and `TestRoadmapStates`, and kept every string the existing HTTP tests assert on.
- **Commits:** First recorded in `417a321` (no decision trailer). **Looking back:** D7 replaced this layout, because the dashboard was still too busy.
### D7. The roadmap spine is the page
- **When:** 2026-12-06, UI redesign session · **Area:** interface
- **Context:** the D6 dashboard (sidebar, Up next card, roadmap list) still felt busy. We looked at the general structure of a public course roadmap: one vertical line, big milestone nodes, cards branching sideways, and the starting knowledge at the top.
- **Options considered:** trim D6 in place; copy that roadmap's look; build an original spine layout with our own styling.
- **Choice:** an original navy/teal/mint layout. A compact header shows the goal, the goal switcher and earned progress. Below it is one spine: a starting-point node, one node per path step and a goal node. Exercise cards branch off the spine through connectors. Only the active step is expanded; the others keep their exercise inside `<details>`. Profile, Skills gap, AI adviser and History are separate anchored sections below. The sidebar and the duplicate Up next card are gone. On narrow screens the spine moves to the left edge and cards stack beside it.
- **Why:** the plan is the product, so it should be the main view. The starting point is computed from the saved profile by `startingPoint` in `page.go`: requirements already met by declared skills, which `BuildPath` also skips. No planning logic changed. States are shown as text (Completed / Up next / Upcoming) as well as colour. When the AI fails, the active card says so, and the exercise from the graph stays.
- **Agent's role:** I set the direction and the constraints (original design, no copied branding/text/assets, keep every flow). The agent wrote the template, CSS, `TestRoadmapLayout` and `TestStartingPointFromProfile`, and left the integration tests unchanged.
- **Commits:** First recorded in `417a321` (no decision trailer). **Looking back:** not checked in a real browser or at 390px; the spine geometry is CSS-only and unverified visually. D12 replaced the look.
### D8. Outcome-first milestones and a grouped gap summary
- **When:** 2026-12-06, UI refinement session · **Area:** interface, content
- **Context:** milestone cards led with raw skill names ("DevOps"), and the gap was a dense table by default. A learner should see what they will be able to do, and see at a glance what they know and what they still need.
- **Options considered:** generate titles from the skill name; let the adviser write titles; hand-write one `Outcome` per exercise in `internal/learning`, with a generic fallback.
- **Choice:** a hand-written `Exercise.Outcome`, written to match its task (Kubernetes says "on a local … cluster", because the task uses kind or minikube). The fallback is "Use X in a small working example". The active card shows the outcome, one task, a success check (the existing pass check) and the page's only primary button. The skill and levels are a secondary line. The gap opens with Already know / Still need groups (counts, names, *Next* as text and colour) taken from `Analysis.Met/Missing`. The table, with its real graph reasons and edit controls, sits in a native `<details>`. Gap edits redirect to `/?open=gap#gap` so the controls stay open. The gap section moves above Profile. The palette is navy, teal and neutrals (mint removed); future milestones are flat and dashed.
- **Why:** titles stay deterministic and testable, and the adviser still only adds tips. Trade-off: every new catalog skill needs one more hand-written string.
- **Agent's role:** I set the three changes and the constraints. The agent wrote the outcomes, template, CSS, `TestGapSummary` and `TestExerciseOutcomes`, and updated `TestRoadmapLayout` for the new labels and section order.
- **Commits:** First recorded in `c1b662b` (no decision trailer). **Looking back:** not checked in a real browser or at 390px. Outcomes stay; D12 replaced the gap layout.
### D9. Free-text goals by deterministic matching, confirmed before saving
- **When:** 2026-12-06, custom-goal session · **Area:** domain logic, agent feature boundary
- **Context:** learners should be able to describe a goal in their own words, not only pick one of three presets. No live model may be called, and the core must stay deterministic.
- **Options considered:** send the text to an LLM to pick skills; keyword matching against `skills.json` with a review step; free-form skill entry.
- **Choice:** `learning.Propose` matches graph names and a short alias list. Matching is case-insensitive, whole-word, allows a plural "s" and keeps the longest match. "Go" counts only in context. Sentences that read like existing knowledge, and everyday-word names, give unticked candidates. The proposal is a GET and saves nothing. `POST /goal/custom` checks every ID, level, count and size before `Profile.SetCustomGoal` stores the text and targets. The custom goal sits in the goal switcher beside the presets. When nothing matches, the learner picks from the full skill list. Completions now also record the goal title, so a replaced custom goal is still named correctly in history.
- **Why:** it is honest (nothing is shown as AI), testable and it cannot invent skills. The confirmation step catches false positives. Trade-off: no synonyms, negation or role names, so "platform engineer" alone matches nothing. The README lists these limits.
- **Agent's role:** I set the constraints (graph-only, confirm first, no AI wording). The agent wrote the matcher, its alias table, the validation and the table-driven and HTTP tests.
- **Commits:** First recorded in `ded0807` (no decision trailer). **Looking back:** to be filled in.
### D10. Compact progress and a syllabus-style roadmap; no "What changed" on goal switches

- **When:** 2026-12-06, custom-goal session · **Area:** interface
- **Context:** the header repeated progress (percentage, count and a bar with a highlighted "next" segment that looked like progress) and mixed in adviser status. The roadmap used checklist numbers in its headings, and every goal switch added a "What changed" card.
- **Options considered:** tidy the D8 layout in place; borrow the hierarchy of a public course syllabus (compact rows that expand) without copying its look or text.
- **Choice:** the header shows "N of M done", a bar with exactly the done segments filled, and one **Start next step** button. Adviser status moved to its own section; tips stay labelled simulated. Headings lost their numbers. The roadmap is titled "Your path to …" from a new `Goal.Short`. The starting point and non-current milestones are closed `<details>` rows (title plus one line of context), and only the current milestone is open. Goal switches clear the replan; a carried-over row says "carried over from <goal>". The replan card stays for skill and gap edits, and an old stored goal-switch replan is ignored.
- **Why:** one number, one action, and retained progress shown where it matters. Trade-off: the task of a finished or future step needs one click.
- **Agent's role:** I set the direction. The agent rewrote the template and CSS and updated the layout tests on purpose. It added `TestProgressSummary`, `TestGoalSwitchShowsNoWhatChanged` and `TestOldSavedStateStillLoads`.
- **Commits:** First recorded in `ded0807` (no decision trailer). **Looking back:** not checked in a real browser or at 390px. The goal-switch and compact-row rules stay; D12 brought back a % (as a ring) because the chosen design has one.
### D11. Opt-in live Claude adviser, called only on an explicit button press

- **When:** 2026-12-06, live-adviser session · **Area:** agent feature, security
- **Context:** the scored agent feature had only simulated output (D4). A real model should be possible without breaking offline judging, leaking data or letting AI touch the plan.
- **Options considered:** call the model on every page load; add "live" as a stored AI mode; a separate same-origin POST button that renders one answer and saves nothing. Use the official SDK (not stdlib) or raw `net/http`.
- **Choice:** `adviser.Claude` (stdlib) posts once to the fixed Messages API endpoint (`anthropic-version: 2026-10-21`, Bearer key, no tools, `max_tokens` 700). It exists only with `LEARNPATH_LIVE_AI=1`, `ANTHROPIC_API_KEY` and `LEARNPATH_CLAUDE_MODEL`. `POST /ai/live` checks Sec-Fetch-Site/Origin (equivalent to Go 1.25 `http.CrossOriginProtection`; go.mod is 1.24), limits live use to loopback, allows one call at a time, consults with an 8 s limit and renders the page with that `Outcome`. The payload is catalog skill names, coarse levels and unfinished tasks numbered 1..n; no name, years, goal text or IDs. Answers must be JSON `{summary, tips[{step, text}]}` and then pass `Consult` validation. Every failure is a fixed message plus the graph fallback.
- **Why:** money and data leave the machine only on a deliberate click; GETs, edits and mode switches stay offline and free. The simulated modes and their labels are unchanged. Trade-off: no caching, so reloading the result page resends the POST.
- **Agent's role:** I set the contract (env opt-in, payload scope, no retries, labels, fallbacks). The agent wrote the provider, the route, stub-server tests (headers, body, 429/503/529/401/302, malformed, truncated, oversize, timeout, unreachable) and handler tests proving no call without the button, unchanged plan/state and cross-origin refusal.
- **Commits:** see the first commit with trailer `Decision: D11`. **Looking back:** the real model is not verified; local HTTP tests confirm success, failure and retained progress.
### D12. Recreate the chosen LearnPath design in Go templates

- **When:** 2026-12-06, design session · **Area:** interface
- **Context:** I picked a final visual design from a prototype in my own repository (React/Tailwind, mock data). The Go app had to take on its look without its stack, mock data or behaviour.
- **Options considered:** keep D10 and borrow colours only; port the prototype's React code; rebuild its composition in `html/template` and plain CSS, bound to real plan data.
- **Choice:** the third. Its colour tokens (oklch), serif/sans/mono roles, top bar (logo, *Simulated · AI tips* switch, initials avatar), goal title with a progress ring, the *You already know → Still to learn → Do next* snapshot, a 40px rail with numbered nodes, *Now* / *Carried over* badges, violet AI tips with an offline box, and a Progress / *On your record* column. Gap table, Profile and AI panels below it in the same style. Mock-only parts became real forms: the switch posts fixture ↔ outage; skill chips post add/remove; goal chips post `/goal`; the goal dialog is a `<details>` holding the describe-and-confirm flow; **Stuck? Get an AI tip** turns on the fixture. Page values (%, ring arc, initials, known/earned chips, builds-on prerequisites) are computed in `page.go` from the analysis and path; no planning logic changed, and routes and the live adviser are untouched.
- **Why:** the design I chose, with every number real and every control working without JavaScript. Trade-offs: no hours (the domain has no time estimates, so "N to go · next: X" instead); no undo on goal change; the dialog opens inline, not as an overlay; fonts are named but not downloaded; the prototype's dark theme is unused; on phones the section links wrap to a second row.
- **Agent's role:** I named the reference and its limits (visual guidance only; nothing run, installed or followed from it). The agent wrote the template, icons, CSS and `TestDesignControls`, which submits rendered forms through the real handler, and rewrote the layout, progress and gap tests for the new structure; copy changes ("AI tip", "milestones") follow the design.
- **Commits:** see the commit with trailer `Decision: D12`. **Looking back:** not checked in a real browser or at 390px (no browser in the session); layout is verified only through rendered HTML.
### D13. Simplify the Lovable-to-Go port

Removed duplicate progress and the goal-change report; folded secondary panels and kept carried credits on milestones and in the record. Claude edited templates/tests; Atlas checked tests and vet. See commit trailer `Decision: D13`.
### D14. Match the real Lovable screen

Compared the rendered screens. Claude reduced menu links and repeated text, brought the path higher and folded completion details. Go routes, saved progress and adviser behavior stayed unchanged. See commit trailer `Decision: D14`.
### D15. Match approved Lovable commit 1db2965
1280px page, the learner's journey and goal labels, level chips, one 300px record grouped into "Saved for later" and "Credit in this path", purple simulated switch. Fraunces and IBM Plex load from Google Fonts like the approved source (the only outside request; system fonts are the fallback). Routes, saved progress and adviser fallback are unchanged.
### D16. Skills editor as the Lovable modal dialog
"Edit skills & levels" is a link to `/?edit=skills`, which renders a server-side modal (blurred backdrop, scrolls in short windows): ticked rows with a level select for declared skills, goal suggestions unticked, an add row, Cancel/× links and one Save that POSTs `/skills/edit` atomically. No JavaScript; unshown skills, completions and profile fields are untouched.
### D17. Goal preview and completion record
The goal modal opens with the current goal and its planned preview. Preview uses target levels and keeps completion evidence through goal and skill edits. Go tests use in-process HTTP handlers; no real model was called.
### D18. Make the plan explain itself
After comparing Lovable layouts, we carried forward the simplicity, not the exact layout. Free text can suggest catalog goals and starting skills; changes only save after review. The gap derives from confirmed skills, and previews show which completed work can still count. We separate goal readiness from completed milestones and put the practical task and evidence on the next step. Claude Code implemented the Go changes; independent browser and Go checks catch regressions.
### D19. Keep AI helpful and optional
Codex added local Qwen3 4B through Ollama. The Go planner stays deterministic. A missing model does not block the milestone or modify state. See the submission checklist for verification and .worklog/agents/ for tool disclosure.
### D20. Offline exercise catalog for all 100 skills, injected, never hand-written by the coding agent
- **When:** 2026-12-08 · **Area:** data, provenance. **Options:** keep 14 hand-written + generic; generate at runtime; one validated artifact. **Choice:** `skills.enriched.json` (ChatGPT-authored, same ids/names/parents/order as `skills.json` + one `{outcome, task, pass_check}` each) embedded via `skills*.json`, parsed strictly into an immutable `learning.Catalog` passed by `web.WithCatalog`/`PlanWith`. Missing: loud log, starter set, tests skip with NOT PRESENT. Bad: server exits. `skills.json` SHA-256 pinned. **Why:** no model needed at runtime for any skill; provenance testable. **Agent's role:** Claude Code wrote loader/tests only, no exercise text. **Commits:** see the matching decision trailer in the release commit.
### D21. "Generate another exercise": opt-in, draft first, saved per goal + skill + level
- **When:** 2026-12-08 · **Area:** agent feature. **Options:** replace the exercise automatically; save the model text from hidden form fields; keep the draft server-side and accept by token. **Choice:** the last. One same-origin POST to existing opt-in Ollama, strict JSON, bounded fields, escaped output; draft labelled and unsaved; accept stores it in `State.Alternatives` keyed by goal ID+title, skill, level. Failures keep the catalog exercise and state. **Why:** learner chooses; text can't be forged; completion unchanged. **Commits:** see the matching decision trailer in the release commit.
### D22. One progress bar under "Your roadmap" instead of card dashes
- **When:** 2026-12-08 · **Area:** interface. **Choice:** native `<progress>` labelled by the existing count, shown at 0 and at completion; card dashes removed to avoid a duplicate; completion notice adds the readiness count. **Commits:** see the matching decision trailer in the release commit.
### D23. Send the learner's goal wording to "Generate another exercise"
- **When:** 2026-12-08 · **Area:** agent feature. **Problem:** a custom goal ("Automate expense reports with Python") is titled "Learn Python", and only the title reached the model, so drafts lost the reason. **Choice:** keep the concise title; for a custom goal add the confirmed text as `learner_goal_words`, its own JSON field in the user message (squashed, ≤300 chars), with the system message calling it background, never a request. No name, years, evidence or IDs. The catalog exercise stays the default; a draft is saved only if accepted. **Tests:** real Ollama provider against a loopback `httptest` server checks the exact phrase, role separation and unchanged state before accepting. **Commits:** see the matching decision trailer in the release commit.
### D24. "Generate another exercise" must produce a different deliverable, and repeats are not offered
- **When:** 2026-12-08 · **Area:** agent feature. **Context:** real Qwen answered the Python milestone with nearly the built-in CSV-by-category task. **Options:** retry until different; semantic similarity; a deliverable-first prompt plus a conservative repeat check. **Choice:** the last. The schema asks for `deliverable` first, then outcome/task/pass_check naming it; the built-in and any accepted alternative are sent to avoid. `checkDistinct` refuses only exact or very near tasks (Dice ≥ 0.8 on content words) or a reused output file (conventional and tech names ignored); same topic passes. No automatic retry; temperature 0.7 for exercises only, so **Try again** can differ. *What's different* is derived from file names in both texts, shown only when the draft names its deliverable. **Why:** an AI draft is only worth showing if it is new practice; claims stay checkable. **Tests:** realistic repeats, same-topic alternatives, multiline/bad output, unchanged state, one call per press. Real Qwen: 5/5 different deliverables (README). **Commits:** see the matching decision trailer in the release commit.
### D25. Local Markdown export of the learning record
- **When:** 2026-12-08 · **Area:** trust, data. **Options:** JSON dump of state; printable page; Markdown download. **Choice:** `GET /record.md`, a same-browser download with a fixed ASCII filename, `no-store`, `nosniff`. Finished milestones only, oldest first: skill, level, goal, date, evidence (escaped inline Markdown). Leaves out name, years, unfinished steps, AI text, settings; the page lists the fields; the file says self-checked, not certified. **Why:** learners own their evidence without hosting or sharing. **Commits:** see the matching decision trailer in the release commit.
### D26. First-visit example callout
- **When:** 2026-12-08 · **Area:** interface, trust. **Choice:** the sample learner gets an *Example* note with links to the existing **Starting point** and goal dialog; it goes once the profile differs from the sample or a custom goal is saved. A preset switch keeps it (profile still synthetic) with adjusted wording. No data deleted, no new page. UI is provisional until the scoped Lovable reference arrives. **Looking back:** not checked in a browser (headless Chromium lacks a system library here).
### D27. Mini-task checklists: separate validated asset, ticks keyed by skill + level + exercise variant
- **When:** 2026-12-08 · **Area:** data, progress, interface. **Context:** the owner asked for several checkable mini-tasks per skill, with no redesign. **Options:** edit `skills.enriched.json`; generate tasks at runtime; a separate ChatGPT file validated against the prior one. Store ticks per goal, or per skill + level + variant. Save on every click (needs JS), or native checkboxes sent by **Save ticks** or **Finish milestone**.
- **Choice:** `skills.checklists.json` (same 100 rows, byte-identical exercises, plus `setup/build/verify`) parsed strictly by `learning.ParseChecklists`. If absent: no checklist, old behaviour. If invalid: the server stops. Ticks live in `Profile.Checklists`, keyed by skill, level and a hash of the exercise. `CompleteStepWith` needs all ticks for built-in exercises only; earlier completions are never re-checked. Forms carry level and variant, so stale tabs are refused, and both posts check the origin. Alternatives have no checklist and leave the built-in ticks saved. **Why:** credit stays honest; nothing generic is invented. **Agent's role:** Claude Code wrote the loader, gate, UI and tests with a synthetic fixture; the validated 100-skill asset ships here. **Commits:** see the matching decision trailer in the release commit. **Looking back:** not checked in a browser (headless Chromium lacks `libnspr4`).

### D28. Release checklist verification

- **When:** 2026-12-08. Codex updated assertions for the current sample controls, export copy and alternative draft layout, and checked the embedded checklist asset against its disk bytes. The real 100-skill asset remains separate from the preserved catalog. Make my own opens a blank goal dialog; its pristine-state guard remains in place. Go vet and focused tests passed; full tests hit the sandbox loopback listener restriction, and all other web tests passed separately. Browser review remains outstanding.

### D29. Keep finished evidence tied to its original exercise
- Save the exercise outcome, task and success check with each new completion; never infer a missing snapshot from the current goal. This keeps earned credit portable without rewriting what the learner did.
- A cross-goal regression checks two different alternatives, the exported record and older completions.

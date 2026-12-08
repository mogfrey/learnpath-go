# Agent guidance for this repository

Go learning-path app for the Proxify "Go beyond your stack" challenge. Read
`README.md` for behaviour and `.worklog/README.md` for decisions.

## Hard rules

- **Go standard library only.** No third-party modules, no frameworks, no
  JavaScript, no database. Do not add other languages.
- **Never call a real LLM or paid API** unless a future decision explicitly adds
  an opt-in provider behind `adviser.Adviser`. That provider must require
  explicit config, and tests must use `httptest`. Label simulated output as
  simulated in the UI.
- Core decisions (gap, order, pass checks, completion) stay deterministic in
  `internal/learning`. The adviser may only add text through `adviser.Consult`,
  or offer an alternative exercise through `adviser.Alternative` that the
  learner must accept (D21); neither changes the plan or completion.
- Keep `skills.json`, `PROXIFY_BRIEF.md` and `STACK_TIERS.md` unmodified.
- No secrets, personal names, emails, absolute home paths or account IDs in
  code, data, logs or docs. Example data is synthetic.
- Do not commit, push or rewrite history unless the human asks. Commits that
  carry out a logged decision end with a `Decision: Dn` trailer.

## Workflow

```sh
gofmt -l .     # must print nothing
go vet ./...
go test ./...
go run ./cmd/learnpath   # http://127.0.0.1:8080
```

- Add or change behaviour with a test in the same package. Use table-driven
  tests where it fits. Use `internal/web/web_test.go` for end-to-end HTTP flows.
- Validation failures wrap `learning.ErrInvalid`. The web layer shows them on
  the page and treats any other error as a 500.
- New goals go in `internal/learning/goals.go`. Give every goal skill and its
  graph ancestors a hand-written exercise in `exercises.go`. The
  `TestPathHasExerciseAndPassCheckPerStep` test enforces this for the starter
  set. At runtime the app uses the offline catalog `skills.enriched.json`
  when it is embedded (D20); do not hand-edit or regenerate it. Mini-task
  checklists come only from the separate `skills.checklists.json` (D27); do
  not edit `skills.enriched.json` to add them, and never fill missing
  mini-tasks with generated or generic text.
- When you make a real design choice, append a `Dn` entry to
  `.worklog/README.md`. Keep the file under 200 lines.

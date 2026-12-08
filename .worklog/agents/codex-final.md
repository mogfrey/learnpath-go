# Sanitized Codex session excerpts

Final answer excerpts from two local Codex runs. Raw tool traces, paths, emails and account IDs are excluded. These excerpts are not full transcripts.

## Checklist release fixes

> Implemented the release fixes in the private worktree. “Make my own” now opens a blank goal dialog, and its pristine-state guard rejects stale submissions without clearing returning work. I updated the four drifting tests to check the current controls, export wording and alternative-exercise behavior, and corrected the README and handoff.

## Preserve exercise and evidence together

> Implemented the completion snapshot fix. New completions save the selected exercise’s outcome, task, pass check, and available source and variant alongside the evidence. Carried-over milestones and exports use that snapshot; older completions without one show that the exercise details were not saved.

> Added a regression covering different alternatives under two goals, export, and a historical completion without a snapshot. Existing earned-credit and checklist behavior remains intact.

Independent on-device validation after the runs: full Go suite, Go vet, unchanged catalog assets and clean diff check.

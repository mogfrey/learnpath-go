# LearnPath submission checklist
Official deadline: Wednesday, 9 December 2026, 11:00 a.m. Kenya time (09:00 CET). Assigned distance: Medium. Stack: Go.

## What judges should see
- **Saved profile:** describe experience, review suggested skills and levels, confirm, and reload.
- **Skill gaps:** goal readiness and the reason each missing skill matters, calculated from confirmed skills.
- **Learning roadmap:** a custom goal yields practical steps in prerequisite order; prior knowledge is credited, not assigned again.
- **Progress that survives a change:** save partial checklist ticks, then finish a milestone with evidence. Preview a related goal and switch; the relevant credit and exact finished exercise carry over together.
- **AI adds advice, not dependency:** opt in to live local Qwen tips. If the model cannot respond, keep the same step and saved progress. Offline fallback does not require a model.
- **AI earns its place:** with local Qwen on, **Generate another exercise** asks for a different deliverable; a draft that repeats the current task or its output file is not offered (*No different exercise this time*), and nothing changes.
- **Your record is yours:** **Export learning record** in the Learning record saves finished work and self-reported evidence to this device only. It is self-checked, not a certificate.
- **First visit is honest:** the synthetic learner is marked as a sample, with controls to keep it or start your own profile.

## Final handoff
- [x] The enriched and checklist assets are present; tests pin the preserved files and validate the 100 exercises and 300 checklist tasks.
- [x] Full Go tests and vet passed locally with loopback, including the original-exercise carryover regression. Original starter graph and brief remain unchanged.
- [x] Desktop and mobile browser checks passed for skill confirmation, no-match/manual input and automatic replanning. Keyboard opened the Starting Point and moved into its controls. No horizontal overflow at 320px, 390px or 1360px in that check.
- [x] Real local Qwen tip and actual isolated model disconnection tested. Neither changed saved learner state. The private demo shortens the live wait and labels that cut.
- [x] Local release checkout preserves all original Git commits and excludes temporary QA output and runtime data.
- [x] README, decision log (under 200 lines) and agent disclosure included. Sanitized session evidence is in .worklog/agents/; raw sessions are excluded.
- [x] Real local Qwen (2026-12-08, candidate build on its own port and state file): five presses on the Python milestone gave five different deliverables; one was used, the milestone finished and the record downloaded; the download left state unchanged. Go tests cover repeats, bad output and unchanged progress.
- [x] Browser verification covered desktop and 390px, keyboard entry, the sample choice, record download, local alternatives and actual outage. The repeat rejection is covered by Go tests.
- [ ] Owner: publish the reviewed release copy in a **public** GitHub repository. Do not squash, rebase or force-push.
- [ ] Owner: review the 2:35 narrated and captioned demo and host the approved video (maximum three minutes). Check repo and video links while signed out.
- [ ] Owner: enter project name, summary, description, repo, demo link and Go, then submit and verify the receipt.

## Suggested form copy
**Name:** LearnPath

**Summary:** Turn the skills you already have into a practical path to your next engineering goal, without starting from scratch when the goal changes.

**Description:** Describe what you want to do and what you already know. LearnPath lets you review those inputs, then uses a Go skill graph to explain your gaps and build a practical roadmap. Every catalog skill has three checkable practice steps. Finish a milestone with evidence, and the right work still counts when your goal changes. Optional local AI can coach you on the current task or suggest a different exercise without replacing the offline default unless you choose it. If the model is unavailable, the plan and progress still work.

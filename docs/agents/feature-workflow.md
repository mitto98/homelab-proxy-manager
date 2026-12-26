# Feature workflow

The standard procedure for every new feature. Bug fixes, docs and small changes do not need it.

1. **Plan the behaviour.** Read the code involved, then ask the user to confirm the behaviour interactively (`AskUserQuestion`): the choices that are theirs, with a recommendation. Continue only when they have confirmed; an answer that opens a discussion is not a confirmation.
2. **Fix the contract.** The main session writes and commits what the subtasks share (`api/openapi.yaml` and its generated code, types, stubs that compile), so agents can work in parallel. Give each file one owner.
3. **Plan and test: Sonnet agents.** One per subtask. Each writes a short implementation plan and the tests that prove the behaviour, and no implementation. The tests must fail because the behaviour is missing, not because they are broken.
4. **Review and commit the tests.** The main session checks them against the confirmed behaviour before anyone implements.
5. **Implement: Haiku agents.** One per subtask, given the plan and the tests. Each iterates until its tests pass. They never change, skip or weaken a test; one that looks wrong is reported to the main session, which decides.
6. **Verify: one Sonnet agent.** When every subtask is done, a fresh agent reviews the whole diff against the confirmed behaviour, runs all the checks CI runs, and reports findings. The main session has them fixed and checked again.

Agents share the working tree, so they do not commit, switch branches or stash; the main session commits.

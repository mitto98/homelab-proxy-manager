# Feature workflow

The standard procedure for every new feature. Bug fixes, refactors, dependency bumps and documentation changes do not need it.

The session that talks to the user is the **orchestrator**. It plans, owns the contract, commits, and starts the other agents (the Agent tool, with the `model` named below).

1. **Plan the behaviour.** Read the code, `GLOSSARY.md` and the ADRs the feature touches. Describe what the user will see, the limits, the failure cases and any ADR it contradicts. Ask for confirmation interactively (AskUserQuestion). Write no code before the user approves.
2. **Write the contract.** Put the approved behaviour in `docs/specs/<feature>.md`, split into subtasks that own separate files. Add the interfaces the subtasks share (`api/openapi.yaml`, generated code, Go signatures as stubs) so tests compile before the feature exists. Commit it.
3. **Tests, by `sonnet` agents**, one per subtask, in parallel. Each reads the spec, writes the tests of its subtask and shows that they fail for the right reason: the behaviour is missing, not a broken test. They write no implementation. The orchestrator reviews the tests against the spec and commits them.
4. **Implementation, by `haiku` agents**, one per subtask, in parallel where the files are separate. Each iterates until its tests pass. They do not edit, skip or weaken a test; an agent that believes a test is wrong stops and reports it, and the orchestrator decides. The orchestrator checks that the committed tests are unchanged.
5. **Verification, by one new `sonnet` agent**, after all of step 4 is done. It did not write any of the work. It compares the whole diff with the spec, runs the gates in `CONTRIBUTING.md`, looks for untested failure cases, and reports findings without fixing them.
6. **Finish.** The orchestrator resolves the findings, runs the gates again, updates the documentation (user guide, `docs/architecture.md`, an ADR for a decision that is hard to reverse) and opens a draft pull request that says what could not be tested.

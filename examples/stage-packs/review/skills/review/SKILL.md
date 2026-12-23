---
name: review
description: How to review the changes of a stage; use when reviewing a diff or fixing review findings.
---

# Reviewing a stage's changes

1. Read the diff of the stage, not the whole repository.
2. Check that the change does what the stage description asks and that the tests cover it.
3. Report only problems you can point to in the diff: a wrong result, a missing test, a broken edge case.
4. Do not ask for refactoring or style changes that the stage did not touch.

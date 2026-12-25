# Planned stages for a code change

A planning agent splits a change into parts. Each part becomes an `implement` stage that has to pass the test
command, and a `review` stage looks at the parts together. The stages come from two stage packs in `stages/`,
which the flow takes as a library with `templates_from`.

Stages share the working directory in this flow, so the prompt of `plan` tells the planner to chain the parts that
touch the same files and to run side by side only the ones that do not. `max_parallel_total: 2` keeps the machine
from running every test suite at once.

```bash
# Check the flow, then check a plan file against it without a run
afm validate examples/planned-code/flow.yaml
afm validate --stage-plan examples/planned-code/stages.example.json examples/planned-code/flow.yaml

# See the templates the packs became
afm validate --show-resolved examples/planned-code/flow.yaml

# Run it in a scratch project with a `make test` target (change `test_command` in a pack's `params` for another)
cd /path/to/your/project
afm run /path/to/afm/examples/planned-code/flow.yaml
```

`stages.example.json` is a plan the agent could write. Another repository's packs work the same way: use
`{git: ..., ref: ..., path: ...}` with `pick: [implement, review]`. See
[Planned stages](../../docs/planned-stages.md).

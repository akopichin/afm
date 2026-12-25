# Planned stages without code

A flow for a task that has nothing to do with software: study the competitors of a product and write one digest.
It needs no repository, no Git and no build tools; agents work in the current directory.

The planning agent (`choose`) decides how many companies there are. When the flow reaches the insertion point
`research`, afm adds one `research` stage per company, all side by side (`max_parallel_total: 3` lets three work at
once), and `digest` starts when every one of them is done.

```bash
# Check the flow, then check a plan file against it without a run
afm validate examples/planned-research/flow.yaml
afm validate --stage-plan examples/planned-research/stages.example.json examples/planned-research/flow.yaml

# Run it in an empty scratch directory
mkdir /tmp/scan && cd /tmp/scan
afm run /path/to/afm/examples/planned-research/flow.yaml
```

`stages.example.json` is a plan the agent could write. The `research` template verifies each report with an AI review
step that runs the `claude` command; change `command` if your agent is another one.

See [Planned stages](../../docs/planned-stages.md) for the format and the rules.

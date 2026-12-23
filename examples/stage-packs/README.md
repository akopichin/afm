# Stage pack example

`review/` is a [stage pack](../../docs/stage-packs.md): a `stage.yaml` with parameters, a test gate script, a
review skill and one agent recipe (`review-reviewer`, named after the pack). `flows/` holds two flows that
plug the same pack in with different predecessors and parameters:

| Flow | What it shows |
|---|---|
| [`flows/go-service.yaml`](flows/go-service.yaml) | The pack after one stage; one parameter (`test_command`) set, the rest default. |
| [`flows/docs-site.yaml`](flows/docs-site.yaml) | The same pack after two stages, two parameters set and the `description` replaced next to `use`. |

```bash
# Check both flows; --show-resolved prints the flow with the pack expanded
afm validate examples/stage-packs/flows/go-service.yaml
afm validate --show-resolved examples/stage-packs/flows/docs-site.yaml

# Run one in a scratch project (agents work in the current directory): `use: ../review` is relative to the flow
# file, so keep the `review/` folder next to `flows/`, or point `use` at where you copied the pack
cd /path/to/your/project
afm run /path/to/afm/examples/stage-packs/flows/go-service.yaml
```

The review step runs a Claude command named `review-reviewer`. Its recipe is in `review/agents.yaml`; a command
of the same name in your `.afm/config.yaml` replaces it. The recipe reads `CLAUDE_CODE_OAUTH_TOKEN` from your
environment.

# Snapforge

Snapforge monitors the Snapcrafters repositories listed in [Tokenator](https://github.com/snapcrafters/tokenator).
Every two hours, GitHub Actions checks workflows, testing issues and pull requests.
Snapforge can rerun failed jobs, re-enable inactive workflows, post FYIs and
stage validated repairs on a fork. Opening an upstream repair PR requires operator approval.

- **Operate** · [Start the dashboard](docs/dashboard.md#configuration-and-startup) · [Review a repair](docs/dashboard.md#review-or-approve-a-repair)
- **Investigate** · [Follow a monitor run](docs/actions-pipeline.md) · [Recover interrupted work](docs/observability.md#recover-an-interrupted-run)
- **Contribute** · [Code map](docs/architecture.md) · [Agent instructions](AGENTS.md) · [All guides](docs/index.md)

## Development

Install [Workshop and LXD](https://ubuntu.com/workshop/docs/tutorial/part-1-get-started/#tut-install).
From the checkout, build the embedded dashboard before running the checks.

```sh
workshop launch
workshop run -- install
workshop run -- generate
workshop run -- check
workshop run -- test
```

For dashboard changes also run `workshop run -- test-production` and
`workshop run -- test-visual`. Use `workshop run -- test-race` for Go race checks.
Inside Workshop, run the [equivalent commands](.workshop/snapforge-dev.yaml) directly.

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
workshop launch snapforge-dev
workshop run snapforge-dev -- install
workshop run snapforge-dev -- generate
workshop run snapforge-dev -- check
workshop run snapforge-dev -- test
```

Run `workshop run snapforge-dev -- test-race` for Go race checks. For dashboard
changes, also run `workshop run snapforge-dev -- test-production` and
`workshop run snapforge-dev -- test-visual`.
Inside Workshop, run the [equivalent commands](.workshop/snapforge-dev.yaml) directly.

[CI](.github/workflows/ci.yml) uses [snapforge-ci](.workshop/snapforge-ci.yaml)
without the development assistants, GitHub CLI or dashboard tunnel. Only the
visual job installs the Chromium libraries and fonts.

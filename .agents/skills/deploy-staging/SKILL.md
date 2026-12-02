---
name: deploy-staging
description: Deploy a committed Snapforge revision to the snapforge-staging host, validate the recreated service and served frontend, and remove superseded staging images. Use only when the user asks to deploy or update this application's staging environment; do not use for Hermes production deployments.
---

# Deploy staging

Use this procedure for an explicitly requested deployment of `main` to `snapforge-staging`. The Actions dashboard on `gha` has its own [operator startup instructions](../../../docs/dashboard.md#configuration-and-startup).

From a clean host checkout at `origin/main`, launch Workshop, confirm SSH access to staging and run the [deployment helper](scripts/deploy.sh).

```bash
./.agents/skills/deploy-staging/scripts/deploy.sh
```

The helper checks source, builds from the committed tree, recreates the staging service with its existing configuration and verifies health and the served frontend. It retains a rollback image and removes superseded image tags. Report the deployed revision, served bundle, health and rollback image. Keep the existing write-actions setting and private host files intact.

import { withRevision } from "@monitor/app/revision-url";

export const evidenceURL = (operation: string, digest: string, revision: string): string =>
  withRevision(`/api/v1/evidence/${encodeURIComponent(operation)}/${encodeURIComponent(digest)}`, revision);

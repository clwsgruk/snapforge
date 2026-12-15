# Preface

Apply to [classifier policy](../../../docs/classifiers.md), recovery and evidence collection.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Diagnosis and authority

Choose a stable diagnosis ID. Document trusted evidence, match scope and recovery.
Rules report matches. The resolver decides authority and routing across jobs.
Review policy revision independently of evidence format. Reconsider verdict reuse
when changing models or guidance.

Request strict structured output for OpenRouter corrections and validate locally
against the published prompt schema. [Historical replay](../../../docs/classifier-analytics.md#replay-historical-classifier-inputs)

## §2 - Rule tests

Test signatures, near misses and competing diagnoses in `internal/triage`.
Assert disposition, fallback, supporting matches, recovery and required validators.

## §3 - Collection replays

Add a [collection replay](../../../fixtures/triage/README.md) when fetching,
redaction, excerpting or job binding can change a verdict. Include provenance
when identical log and annotation text have different authority.

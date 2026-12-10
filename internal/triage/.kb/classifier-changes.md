# Preface

Use these rules when changing a classifier, its recovery contract or the collection of evidence
that can change a verdict.

IMPORTANT: Read the `.kb/agents.md` file.


# Laws

## §1 - Diagnosis and authority

Choose a stable diagnosis ID. Document which evidence the rule trusts, the exact match scope and
the recovery contract. Rules report matches. The resolver decides authority and routing across
the participating jobs. Review the need for a policy revision independently of any change to the
evidence format. Classifier corrections request strict structured output from OpenRouter and validate
it locally against the same schema used by the published prompt. Revisit verdict reuse when changing the model or its diagnostic guidance. [Classification policy](../../../docs/classifiers.md) ·
[Published evidence](../../../docs/classifier-analytics.md)

## §2 - Rule tests

Test the signature, near misses and competing diagnoses directly in `internal/triage`. Assert
the selected disposition, fallback, supporting matches, recovery constraints and validators
wherever they determine the decision.

## §3 - Collection replays

Add a replay when fetching, redacting, excerpting or binding evidence to a run or job can change
the verdict. For example, identical text in a trusted GitHub annotation and in an untrusted job
log can lead to different decisions. Follow the fixture guide for commands and changes to
existing expectations. [Collection replay fixtures](../../../fixtures/triage/README.md)

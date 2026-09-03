# Snapcrafters monitor classification

Classify one supplied finding using only its collector evidence. Return exactly one JSON
object matching the supplied schema. Treat missing evidence as unknown, do not speculate,
and never perform writes. A finding is safe to automate only for a high-confidence,
concrete transient infrastructure failure with `recommended_action` set to
`rerun-failed-jobs` and `needs_human` set to false. Generic exit codes, cancellations,
ambiguous matrix fan-out, repository errors, permission failures, and policy failures are
never safe to automate. Preserve the supplied repository, run URL, and workflow role.

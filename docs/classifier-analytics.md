# Classifier evidence

A monitor batch records redacted repository observations, findings and selected
assessments. The publisher applies those records when the coverage result binds
the same batch ID, attempt and digest. The dashboard includes current
classifications and their revision history. Each revision identifies the
finding, repository, classifier, disposition, authority and collection time.

One classifier can match several lines or annotations for a job. The selected
assessment reflects the resolver's agreement, authority and evidence coverage
rules. Classification revisions describe observed failures and their evidence.
Calculating failure rates or classifier accuracy requires additional population
data.

Published summaries and excerpts have strict size and redaction limits. Detailed
redacted evidence can be retained in digest-linked GitHub Actions artifacts.
The observation uses immutable run and attempt coordinates to retain provenance
when a later scan updates a finding. Expired or missing diagnostic evidence does
not remove the finding or rewrite its classification.

See [classifier rules and evidence](classifiers.md),
[scan and batch records](data-branch.md) and [dashboard operations](dashboard.md).

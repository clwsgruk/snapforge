# Action history

Open the finding's operation in the dashboard. Its owner links to the
controller run and attempt. Phases show what ran and when. Each accepted
result has an audit event and an immutable [data receipt](data-branch.md#records).
The operation retains pending, skipped, failed and provisional outcomes with
their reasons.

For a repair, open the round details for validation results and public
evidence. The exact validated patch and the staged fork compare are available
when their corresponding phases succeed. A validated patch can remain
available even when staging was skipped. The proposal states whether the
repair is ready for review and whether a PR opened.

For a decision, use its request ID to follow the accepted intent to the
reserved child. An effect receipt links to the affected GitHub run, workflow, issue or pull
request, or to the staged comparison it confirmed. A retry has its own operation linked to
the predecessor. See [recover an interrupted run](observability.md#recover-an-interrupted-run)
when evidence or a receipt is missing.

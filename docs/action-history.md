# Action history

The data branch retains immutable audit entries for Snapforge operations and
operator requests. The publisher stores an event receipt in the same commit as
its operation update and the regenerated dashboard. Replaying an accepted event
with its existing digest preserves that receipt.

A decision's request ID ties the operator response to the published intent and
follow-up operation. Completed target effects include a typed receipt with the
applicable GitHub URL. Pending, skipped and failed outcomes remain visible in the
operation record with their reported reason and Actions attempt.

Use the dashboard's operation history to trace a scan, repair, decision or
apply step. See [data-branch records](data-branch.md) and
[dashboard operations](dashboard.md#operations-interface).

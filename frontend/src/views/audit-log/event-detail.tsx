import { ReviewCard } from "@monitor/components/review-card";
import type { ActionEvent } from "@monitor/lib/dashboard-types";
import { humanize } from "@monitor/views/workflows/lib/operation-presentation";
import { OperationLink } from "@monitor/views/workflows/operation-link";

export function EventDetail({ event }: { event: ActionEvent }): React.JSX.Element {
  return (
    <>
      <dl className="history-facts">
        <div>
          <dt>Actor</dt>
          <dd>
            {event.actor_identity} · {event.actor_type === "operator" ? "Operator" : "Service"}
          </dd>
        </div>
        <div>
          <dt>Recorded</dt>
          <dd>
            <time dateTime={event.occurred_at}>{event.occurred_at}</time>
          </dd>
        </div>
        <div>
          <dt>Event ID</dt>
          <dd>{event.id}</dd>
        </div>
        <div>
          <dt>Target repository</dt>
          <dd>{event.repository || "All repositories"}</dd>
        </div>
        {event.branch && (
          <div>
            <dt>Branch</dt>
            <dd>{event.branch}</dd>
          </div>
        )}
        {event.commit_sha && (
          <div>
            <dt>Commit</dt>
            <dd>{event.commit_sha}</dd>
          </div>
        )}
      </dl>
      {event.external_url && (
        <OperationLink url={event.external_url}>{event.external_label ?? "View recorded effect"}</OperationLink>
      )}
    </>
  );
}

export function EventCards({ events }: { events: ActionEvent[] }): React.JSX.Element {
  return (
    <section>
      <h3>Audit events</h3>
      {events.map((event) => (
        <ReviewCard
          key={event.id}
          title={humanize(event.action)}
          context={String(event.id)}
          meta={event.actor_identity}
        >
          <EventDetail event={event} />
        </ReviewCard>
      ))}
    </section>
  );
}

import "./repair-summary.css";
import { parseObject } from "@monitor/components/review-json";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type { SnapshotOperation } from "@monitor/lib/dashboard-types";
import { isString } from "@monitor/lib/json";
import type { Session } from "@monitor/views/agent-runs/session-record";

import { humanize, operationLabel, operationReason, repairStagingLabel } from "./lib/operation-presentation";
import type { RepairRound } from "./lib/repair-rounds";
import { attemptTone } from "./repair-attempts";

function agentSummary(session?: Session | null): string | undefined {
  if (!session || !["completed", "no-change"].includes(session.status)) return undefined;

  const answer = session.answer ?? parseObject(session.result);

  if (isString(answer?.summary)) return answer.summary.trim();

  if (answer || session.result.trimStart().startsWith("{")) return undefined;

  // Older workers publish just a title and summary before the detailed evidence.
  return session.result.trim().split("\n", 2).join("\n");
}

export function repairState(operation: SnapshotOperation, rounds: RepairRound[]): string | undefined {
  const attempt = rounds.at(0)?.attempt;
  const checks = attempt?.validations ?? [];
  const failed = checks.filter((check) => check.status === "failed").map((check) => check.name);
  const passed = checks.filter((check) => check.status === "passed").length;
  const reason = operationReason(operation);

  if (operation.outcome !== "validation-exhausted" || attempt?.status !== "rejected") return reason;

  if (!failed.length && attempt.failed_validator) failed.push(attempt.failed_validator);

  if (!failed.length) return reason;

  const progress = passed ? ` ${passed} of ${checks.length} checks passed.` : "";

  const previous = rounds.slice(1).find((round) => round.attempt.status === "validated");
  const earlier = previous ? `Attempt ${previous.attempt.iteration} passed validation. ` : "";

  return `${earlier}Attempt ${attempt.iteration} failed on ${failed.join(", ")}.${progress}`;
}

export function RepairSummary({
  operation,
  rounds,
  state,
  session,
}: {
  operation: SnapshotOperation;
  rounds: RepairRound[];
  state?: string;
  session?: Session | null;
}): React.JSX.Element {
  const summary = rounds.length > 0 && agentSummary(session);
  const staged = repairStagingLabel(operation);
  const label = operationLabel(operation);
  const chronological = [...rounds];

  chronological.reverse();

  return (
    <section className="repair-summary" aria-label="Summary">
      <h3>{label}</h3>
      {state && <p>{state}</p>}
      {staged && <p>{staged}</p>}
      {summary && (
        <div className="repair-summary__agent">
          <strong>Agent summary · Attempt {rounds[0].attempt.iteration}</strong>
          <p>{summary}</p>
        </div>
      )}
      {rounds.length > 1 && (
        <ol aria-label="Repair progress">
          {chronological.map(({ attempt }) => (
            <li key={attempt.iteration}>
              <StatusIndicator
                tone={attemptTone(attempt)}
                label={`${attempt.iteration} · ${humanize(attempt.status)}`}
              />
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

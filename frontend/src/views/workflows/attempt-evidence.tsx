import { useState } from "react";

import { EvidenceContent, EvidenceFile } from "@monitor/components/evidence-file";
import { StatusIndicator } from "@monitor/components/status-indicator";
import type { OperationValidation, PublicEvidence } from "@monitor/lib/dashboard-types";
import type { AgentRun } from "@monitor/views/agent-runs/agent-run";

import { humanize, type Tone } from "./lib/operation-presentation";
import type { RepairRound } from "./lib/repair-rounds";

type Log = { file: PublicEvidence; command: number };
type Validator = { name: string; status?: string; logs: Log[] };

function validationTone(status: OperationValidation["status"]): Tone {
  if (status === "passed") return "success";

  if (status === "failed") return "error";

  return "information";
}

type AttemptFiles = { primary: PublicEvidence[]; validators: Validator[] };

// Supplemental logs carry a round prefix. The validated bundle omits it.
function groupFiles({ files, attempt }: RepairRound): AttemptFiles {
  const validators = new Map<number, Validator>();
  const primary = [];
  const prefix = `round-${attempt.iteration}-`;

  attempt.validations?.forEach((check, index) => validators.set(index + 1, { ...check, logs: [] }));

  for (const file of files) {
    const { name, kind } = file.ref;
    const local = name.startsWith(prefix) ? name.slice(prefix.length) : name;
    const match = kind === "log" && /^validator-(\d{2,})(?:-command-(\d{2,}))?\.log$/.exec(local);

    if (!match) {
      primary.push(file);
      continue;
    }

    const index = Number(match[1]);
    const group = validators.get(index) ?? { name: `Validator ${index}`, logs: [] };

    group.logs.push({ file, command: Number(match.at(2) ?? 0) });
    validators.set(index, group);
  }

  primary.sort((a, b) => Number(b.ref.kind === "patch") - Number(a.ref.kind === "patch"));

  return { primary, validators: [...validators.values()] };
}

function ValidatorRow({
  check,
  operation,
  revision,
}: {
  check: Validator;
  operation: string;
  revision?: string;
}): React.JSX.Element {
  const [requested, setRequested] = useState(false);

  const heading = (
    <>
      <span>{check.name}</span>
      {check.status && <StatusIndicator tone={validationTone(check.status)} label={humanize(check.status)} />}
    </>
  );

  if (!revision || !check.logs.length) return <div className="validator-row__heading">{heading}</div>;

  const ordered = [...check.logs];

  ordered.sort((a, b) => a.command - b.command);

  return (
    <details
      className="validator-row"
      onToggle={(event) => {
        if (event.currentTarget.open) setRequested(true);
      }}
    >
      <summary className="validator-row__heading">{heading}</summary>
      {requested &&
        ordered.map(({ file, command }) => (
          <div className="validator-row__output" key={`${file.event_id}/${file.member}`}>
            <strong title={file.ref.name}>{command ? `Command ${command}` : "Summary"}</strong>
            <EvidenceContent item={file} operation={operation} revision={revision} />
          </div>
        ))}
    </details>
  );
}

function TranscriptLink({
  run,
  revision,
  multiple,
}: {
  run: AgentRun;
  revision: string;
  multiple: boolean;
}): React.JSX.Element {
  const query = new URLSearchParams({ run: run.id, tab: "transcript", revision });

  return (
    <a className="app-link" href={`/agent-runs?${query}`} target="_blank" rel="noopener noreferrer">
      View full transcript{multiple && ` · ${run.context}`}
      <span className="monitor-visually-hidden"> (opens in a new tab)</span>
    </a>
  );
}

export function AttemptEvidence({ round, revision }: { round: RepairRound; revision?: string }): React.JSX.Element {
  const { attempt, source, runs } = round;
  const { primary, validators } = groupFiles(round);

  return (
    <>
      {revision && (primary.length > 0 || runs.length > 0) && (
        <section className="operation-public-evidence" aria-label={`Files for attempt ${attempt.iteration}`}>
          <div className="attempt-files__heading">
            <h4>Files</h4>
            {runs.map((run) => (
              <TranscriptLink key={run.id} run={run} revision={revision} multiple={runs.length > 1} />
            ))}
          </div>
          {primary.map((file) => {
            const agent = file.ref.name === `round-${attempt.iteration}-agent.log`;
            const label = agent ? "Agent log" : file.ref.name;

            return (
              <EvidenceFile
                key={`${file.event_id}/${file.member}`}
                revision={revision}
                item={file}
                operation={source.id}
                label={file.ref.kind === "patch" ? "Patch" : label}
              />
            );
          })}
        </section>
      )}
      {validators.length > 0 && (
        <section aria-label={`Validators for attempt ${attempt.iteration}`}>
          <h4>Validators</h4>
          <ul className="operation-validator-list">
            {validators.map((check) => (
              <li key={check.name}>
                <ValidatorRow check={check} operation={source.id} revision={revision} />
              </li>
            ))}
          </ul>
        </section>
      )}
    </>
  );
}

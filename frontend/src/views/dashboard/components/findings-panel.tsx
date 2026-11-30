import { EmptyState } from "@monitor/components/empty-state";
import { StatusIndicator } from "@monitor/components/status-indicator";
import { TableSurface } from "@monitor/components/table-surface";
import type { Finding } from "@monitor/lib/dashboard-types";
import { repositoryName } from "@monitor/lib/repository";
import { ExternalLink } from "@monitor/views/dashboard/components/external-link";

export const FindingsPanel = ({ findings }: { findings: Finding[] }): React.JSX.Element => {
  const open = findings.filter((finding) => finding.status === "open");

  return (
    <section className="attention-panel" aria-labelledby="findings-heading">
      <div className="section-heading">
        <div>
          <span className="eyebrow">Repository findings</span>
          <h2 id="findings-heading">Open findings</h2>
        </div>
        <StatusIndicator tone={open.length > 0 ? "warning" : "success"} label={`${open.length} open`} />
      </div>
      <TableSurface className="snapshot-findings-shell">
        <table className="monitor-table snapshot-findings" aria-label="Open repository findings">
          <thead>
            <tr>
              <th scope="col">Repository</th>
              <th scope="col">Finding</th>
              <th scope="col">Last observed</th>
              <th scope="col">Evidence</th>
            </tr>
          </thead>
          <tbody>
            {open.map((finding) => (
              <tr key={finding.id}>
                <td>{repositoryName(finding.repository)}</td>
                <td>{finding.summary}</td>
                <td>
                  <time dateTime={finding.last_seen_at}>{finding.last_seen_at}</time>
                </td>
                <td>
                  <ExternalLink url={finding.source_url} label="Inspect failure" />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableSurface>
      {open.length === 0 && <EmptyState>No open findings.</EmptyState>}
    </section>
  );
};

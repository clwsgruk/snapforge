import { Button } from "@canonical/react-ds-global";
import { useCallback } from "react";

import { navigate, useLocation } from "@monitor/app/router";
import { EmptyTableRow } from "@monitor/components/empty-state";
import { TableDetailButton } from "@monitor/components/table-detail-button";
import { TableSurface } from "@monitor/components/table-surface";
import { usePolledResource } from "@monitor/hooks/use-polled-resource";
import { repositoryName } from "@monitor/lib/repository";

import { githubLink, readAnalytics, utcDate } from "./analytics-api";
import { AnalyticsFilters } from "./analytics-filters";
import { AnalyticsSummary } from "./analytics-summary";
import { MatchDetail } from "./match-detail";
import "./analytics.css";

const AnalyticsPage = (): React.JSX.Element => {
  const { search } = useLocation();
  const params = new URLSearchParams(search);
  const selected = params.get("match");
  const requestParams = new URLSearchParams(search);

  requestParams.delete("match");

  const query = requestParams.toString();
  const read = useCallback((signal: AbortSignal) => readAnalytics(query, signal), [query]);
  const { data, error, loading, refresh } = usePolledResource(query, read, "Classifier analytics could not be loaded.");
  const overview = data?.overview;

  const update = (name: string, value: string): void => {
    const next = new URLSearchParams(search);

    next.delete("cursor");
    next.delete("as_of");
    next.delete("match");

    if (value) next.set(name, value);
    else next.delete(name);

    navigate(`/analytics?${next}`);
  };

  const selectMatch = (id: number): void => {
    const next = new URLSearchParams(search);

    next.set("match", String(id));
    navigate(`/analytics?${next}`);
  };

  const closeMatch = useCallback((): void => {
    const next = new URLSearchParams(search);

    next.delete("match");
    navigate(`/analytics?${next}`);
  }, [search]);

  const nextPage = (): void => {
    if (!data) return;

    const next = new URLSearchParams(search);

    next.set("cursor", String(data.page.next_cursor));
    next.set("as_of", String(data.overview.as_of));
    navigate(`/analytics?${next}`);
  };

  return (
    <div className="analytics-page">
      <div className="analytics-intro">
        <div>
          <h2>Classifier history</h2>
          <p>Follow recurring infrastructure failures from diagnosis to the evidence and original failure.</p>
        </div>
        <Button
          type="button"
          onClick={() => {
            if (params.has("as_of")) update("as_of", "");
            else refresh();
          }}
        >
          Refresh
        </Button>
      </div>
      <AnalyticsFilters params={params} overview={overview} onChange={update} />
      {error && (
        <div className="notification negative" role="alert">
          <strong>Analytics could not be refreshed.</strong>
          <span>
            {error}
            {data ? " Showing the previous result." : ""}
          </span>
        </div>
      )}
      {loading && <p role="status">Loading classifier history…</p>}
      {overview && <AnalyticsSummary overview={overview} onClassifier={(value) => update("classifier", value)} />}
      <section aria-labelledby="matching-failures-title">
        <h2 id="matching-failures-title">Matching failures</h2>
        <TableSurface className="analytics-table-shell">
          <table className="monitor-table analytics-table">
            <colgroup>
              <col className="analytics-table__job-column" />
              <col className="analytics-table__classifier-column" />
              <col className="analytics-table__evidence-column" />
              <col className="analytics-table__time-column" />
            </colgroup>
            <thead>
              <tr>
                <th scope="col">Repository / job</th>
                <th scope="col">Classifier</th>
                <th scope="col">Evidence</th>
                <th scope="col">Failure (UTC)</th>
              </tr>
            </thead>
            <tbody>
              {data?.page.items.map((row) => {
                const link = githubLink(row.attempt.job_url || row.attempt.attempt_url);
                const jobName = row.attempt.job_name || row.attempt.job_id || "Unknown job";

                return (
                  <tr key={row.id} className={String(row.id) === selected ? "is-selected" : undefined}>
                    <td>
                      <div className="analytics-table__identity">
                        <strong>{repositoryName(row.attempt.repository)}</strong>
                        {link ? (
                          <a
                            className="app-link"
                            href={link}
                            target="_blank"
                            rel="noopener noreferrer"
                            aria-label={`Open failed job for ${row.attempt.repository}: ${jobName}`}
                          >
                            {jobName}
                          </a>
                        ) : (
                          <span>{jobName}</span>
                        )}
                      </div>
                    </td>
                    <td>
                      <TableDetailButton onClick={() => selectMatch(row.id)}>{row.classifier}</TableDetailButton>
                      <small>
                        {row.disposition} · {row.role}
                      </small>
                    </td>
                    <td>
                      <span className="analytics-excerpt">{row.evidence[0] || "No excerpt retained"}</span>
                      <small>
                        {row.complete ? "Complete evidence" : "Incomplete evidence"} · {row.origin}
                      </small>
                    </td>
                    <td>
                      <div className="analytics-table__metadata">
                        <time dateTime={row.attempt.failed_at}>{utcDate(row.attempt.failed_at)}</time>
                        <small>Attempt {row.attempt.run_attempt}</small>
                      </div>
                    </td>
                  </tr>
                );
              })}
              {data && data.page.items.length === 0 && (
                <EmptyTableRow columns={4}>
                  No classifier matches for these filters. Try another date range or filter.
                </EmptyTableRow>
              )}
            </tbody>
          </table>
        </TableSurface>
        <div className="analytics-actions analytics-pagination">
          {params.has("cursor") && (
            <Button type="button" onClick={() => update("cursor", "")}>
              First page
            </Button>
          )}
          <span>{data?.page.items.length ?? 0} matches on this page</span>
          {Boolean(data?.page.next_cursor) && (
            <Button type="button" onClick={nextPage}>
              Next page
            </Button>
          )}
        </div>
      </section>
      {selected && <MatchDetail id={selected} onClose={closeMatch} onSelect={selectMatch} />}
    </div>
  );
};

export default AnalyticsPage;

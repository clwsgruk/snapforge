import { Button } from "@canonical/react-ds-global";

import { FilterField } from "@monitor/components/filter-field";

import type { Overview } from "./analytics-types";

type Props = {
  params: URLSearchParams;
  overview: Overview | undefined;
  onChange: (name: string, value: string) => void;
};

export const AnalyticsFilters = ({ params, overview, onChange }: Props): React.JSX.Element => {
  const today = new Date();
  const from = new Date(today);

  from.setUTCDate(today.getUTCDate() - 29);

  const to = new Date(today);

  to.setUTCDate(today.getUTCDate() + 1);

  const select = (name: string, label: string, choices: string[], allLabel: string): React.JSX.Element => (
    <FilterField label={label}>
      <select value={params.get(name) ?? ""} onChange={(event) => onChange(name, event.target.value)}>
        <option value="">{allLabel}</option>
        {[...new Set([...choices, ...(params.get(name) ? [params.get(name)!] : [])])].map((value) => (
          <option key={value} value={value}>
            {value}
          </option>
        ))}
      </select>
    </FilterField>
  );

  return (
    <div className="analytics-filter-area">
      <div className="analytics-filters">
        {select("repository", "Repository", overview?.repository_facets ?? [], "All repositories")}
        {select("classifier", "Classifier", overview?.classifier_facets ?? [], "All classifiers")}
        {select("disposition", "Disposition", ["transient", "non-transient", "blocked", "unknown"], "All dispositions")}
        <FilterField label="From (UTC, inclusive)">
          <input
            type="date"
            value={params.get("from")?.slice(0, 10) ?? from.toISOString().slice(0, 10)}
            onChange={(event) => onChange("from", event.target.value ? `${event.target.value}T00:00:00Z` : "")}
          />
        </FilterField>
        <FilterField label="To (UTC, exclusive)">
          <input
            type="date"
            value={params.get("to")?.slice(0, 10) ?? to.toISOString().slice(0, 10)}
            onChange={(event) => onChange("to", event.target.value ? `${event.target.value}T00:00:00Z` : "")}
          />
        </FilterField>
      </div>
      <div className="analytics-actions">
        <Button type="button" onClick={() => onChange("disposition", "transient")}>
          Transient failures
        </Button>
        <span>Default: last 30 UTC days, including today. Maximum range: 366 days.</span>
      </div>
      <details>
        <summary>Advanced filters</summary>
        <div className="analytics-filters analytics-filters--advanced">
          {select(
            "origin",
            "Assessment origin",
            ["live", "backfill", "historical-replay", "all"],
            "Live and saved assessments",
          )}
          {select("producer", "Producer", ["agent", "all"], "Deterministic classifiers")}
          {select(
            "match_role",
            "Role in job decision",
            ["representative", "supporting", "weak", "conflict", "review-only", "unavailable"],
            "All roles",
          )}
        </div>
      </details>
    </div>
  );
};

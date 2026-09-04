import { Chip, Tabs } from "@canonical/react-ds-global";

import { AppLink } from "@monitor/app/router";
import type { Dashboard } from "@monitor/lib/dashboard-types";
import "@monitor/views/configuration/configuration.css";

type Section = "harness" | "agent" | "tokenator";
type ConfigValue = string | number | boolean | null;

const labels: Record<Section, { title: string; description: string }> = {
  harness: {
    title: "Maintenance harness",
    description: "Durability, scheduling, validation, approval and GitHub write guardrails.",
  },
  agent: {
    title: "Agent runtime",
    description: "The swappable remediation provider and its rootless container execution policy.",
  },
  tokenator: {
    title: "Tokenator inventory",
    description: "The repository source used to discover the Snapcrafters estate.",
  },
};

const displayName = (key: string): string =>
  key
    .replaceAll("_", " ")
    .replaceAll("-", " ")
    .replace(/\b\w/g, (letter) => letter.toUpperCase());
const displayValue = (key: string, value: ConfigValue): string => {
  if (value === null || value === "") return "Not configured";
  if (typeof value === "boolean") return value ? "Enabled" : "Disabled";
  if (typeof value === "number" && /(timeout|interval|duration)/i.test(key) && value >= 1_000_000_000) {
    const seconds = value / 1_000_000_000;
    if (seconds >= 3600) return `${seconds / 3600} hours`;
    if (seconds >= 60) return `${seconds / 60} minutes`;
    return `${seconds} seconds`;
  }
  return String(value);
};
const isSensitive = (key: string): boolean => /(secret|password|api.?key|credential)/i.test(key);
const sectionFor = (key: string): Section => {
  if (/(agent|codex|openrouter|model|launcher|podman|container|profile)/i.test(key)) return "agent";
  if (/(tokenator|inventory|repository.?source|repositories)/i.test(key)) return "tokenator";
  return "harness";
};

const isSection = (value: string | undefined): value is Section =>
  value === "harness" || value === "agent" || value === "tokenator";

const ConfigurationPage = ({
  dashboard,
  pathname,
}: {
  dashboard: Dashboard | null;
  pathname: string;
}): React.JSX.Element => {
  const requested = pathname.split("/")[2];
  const section: Section = isSection(requested) ? requested : "harness";
  const values = Object.entries(dashboard?.configuration ?? {}).filter(
    ([key]) => !isSensitive(key) && sectionFor(key) === section,
  );
  if (section === "tokenator" && dashboard?.repository_source && !values.some(([key]) => key === "repository-source")) {
    values.unshift(["repository-source", dashboard.repository_source]);
    values.push(["discovered-repositories", dashboard.repositories.length]);
  }
  const tabs = {
    key: "configuration",
    label: "Configuration areas",
    items: (["harness", "agent", "tokenator"] as Section[]).map((item) => ({
      key: item,
      label: item === "tokenator" ? "Tokenator" : item[0].toUpperCase() + item.slice(1),
      url: `/configuration/${item}`,
    })),
  };
  return (
    <section className="configuration-page" aria-labelledby="configuration-heading">
      <Tabs
        aria-label="Configuration areas"
        currentUrl={`/configuration/${section}`}
        LinkComponent={AppLink}
        navigationRoot={tabs}
      />
      <div className="configuration-intro">
        <div>
          <span className="eyebrow">Effective runtime configuration</span>
          <h2 id="configuration-heading">{labels[section].title}</h2>
          <p>{labels[section].description}</p>
        </div>
        <Chip criticality="information" value="Read only" />
      </div>
      <dl className="configuration-list">
        {values.map(([key, value]) => (
          <div key={key}>
            <dt>{displayName(key)}</dt>
            <dd>{displayValue(key, value)}</dd>
          </div>
        ))}
      </dl>
      {values.length === 0 && (
        <div className="empty-state">
          <h3>No {section} settings published</h3>
          <p>The service does not currently expose effective values for this area.</p>
        </div>
      )}
      {section === "agent" && (
        <aside className="configuration-note">
          <strong>Provider-neutral boundary</strong>
          <p>
            Remediators implement a common interface. Codex credentials are mounted only into the rootless Podman worker
            today; another CLI or API-backed provider can replace it without changing the workflow contract.
          </p>
        </aside>
      )}
      {section === "harness" && (
        <aside className="configuration-note">
          <strong>Journal boundary</strong>
          <p>
            DBOS journals workflow transitions, step results and human decisions. Large agent logs, patches, validation
            logs and built snaps live in the artifact store and are referenced from durable records.
          </p>
        </aside>
      )}
    </section>
  );
};

export default ConfigurationPage;

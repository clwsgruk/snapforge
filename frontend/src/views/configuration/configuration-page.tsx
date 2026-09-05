import { Button, Chip, Tabs } from "@canonical/react-ds-global";
import { useEffect, useMemo, useState } from "react";

import { AppLink } from "@monitor/app/router";
import type { ConfigurationSetting, ConfigurationSnapshot, Dashboard } from "@monitor/lib/dashboard-types";
import { getConfiguration, updateConfiguration } from "@monitor/views/configuration/configuration-actions";
import "@monitor/views/configuration/configuration.css";

type Section = "harness" | "agent" | "tokenator";
type Draft = string | number | boolean | null;

const sections: Record<Section, { title: string; description: string }> = {
  harness: { title: "Maintenance harness", description: "Scheduling, collection, validation and GitHub write policy." },
  agent: { title: "Agent runtime", description: "Remediation profiles and the rootless container execution boundary." },
  tokenator: { title: "Tokenator inventory", description: "The source used to discover the Snapcrafters estate." },
};
const isSection = (value: string | undefined): value is Section =>
  value === "harness" || value === "agent" || value === "tokenator";

const duration = (nanoseconds: number): string => {
  const seconds = nanoseconds / 1_000_000_000;
  if (seconds % 3600 === 0) return `${seconds / 3600}h`;
  if (seconds % 60 === 0) return `${seconds / 60}m`;
  return `${seconds}s`;
};
const displayValue = (setting: ConfigurationSetting, value: unknown): string => {
  if (value === undefined || value === null || value === "") return "Not set";
  if (typeof value === "boolean") return value ? "Enabled" : "Disabled";
  if (setting.type === "duration" && typeof value === "number") return duration(value);
  if (Array.isArray(value)) return value.join(", ");
  if (typeof value === "object") return JSON.stringify(value);
  if (typeof value === "string" || typeof value === "number") return String(value);
  return typeof value === "bigint" ? value.toString() : "Unsupported value";
};
const inputValue = (setting: ConfigurationSetting, value: unknown): string | number => {
  if (value === undefined || value === null) return "";
  if (setting.type === "duration" && typeof value === "number") return value / 1_000_000_000;
  return typeof value === "string" || typeof value === "number" ? value : "";
};
const isDraft = (value: unknown): value is Draft | undefined =>
  value === undefined ||
  value === null ||
  typeof value === "string" ||
  typeof value === "number" ||
  typeof value === "boolean";

const SettingControl = ({
  setting,
  value,
  onChange,
}: {
  setting: ConfigurationSetting;
  value: Draft | undefined;
  onChange: (value: Draft) => void;
}): React.JSX.Element => {
  if (setting.type === "boolean") {
    return (
      <select
        aria-label={`${setting.label} override`}
        value={value === null || value === undefined ? "" : String(value)}
        onChange={(event) => onChange(event.target.value === "" ? null : event.target.value === "true")}
      >
        <option value="">Use deployment default</option>
        <option value="true">Enabled</option>
        <option value="false">Disabled</option>
      </select>
    );
  }
  return (
    <div className="configuration-control">
      <input
        aria-label={`${setting.label} override`}
        min={setting.type === "integer" || setting.type === "duration" ? 1 : undefined}
        placeholder={displayValue(setting, setting.baseline)}
        type={setting.type === "integer" || setting.type === "duration" ? "number" : "text"}
        value={inputValue(setting, value)}
        onChange={(event) => {
          if (event.target.value === "") {
            onChange(null);
            return;
          }
          const raw =
            setting.type === "integer" || setting.type === "duration" ? Number(event.target.value) : event.target.value;
          onChange(setting.type === "duration" && typeof raw === "number" ? raw * 1_000_000_000 : raw);
        }}
      />
      {setting.type === "duration" && <span className="configuration-control__unit">seconds</span>}
    </div>
  );
};

const ConfigurationPage = ({
  dashboard,
  pathname,
  onChanged,
}: {
  dashboard: Dashboard | null;
  pathname: string;
  onChanged: () => void;
}): React.JSX.Element => {
  const requested = pathname.split("/")[2];
  const section: Section = isSection(requested) ? requested : "harness";
  const [snapshot, setSnapshot] = useState<ConfigurationSnapshot | null>(null);
  const [drafts, setDrafts] = useState<Record<string, Draft>>({});
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [writesConfirmed, setWritesConfirmed] = useState(false);

  useEffect(() => {
    const controller = new AbortController();
    getConfiguration(controller.signal)
      .then(setSnapshot)
      .catch((reason: unknown) => {
        if (!controller.signal.aborted) {
          setError(reason instanceof Error ? reason.message : "Configuration could not be loaded.");
        }
      });
    return (): void => controller.abort();
  }, []);

  const settings = useMemo(
    () => snapshot?.settings.filter((item) => item.section === section) ?? [],
    [section, snapshot],
  );
  const dirtyCount = Object.keys(drafts).length;
  const writeSetting = snapshot?.settings.find((item) => item.key === "write-actions");
  const writesDrafted = Object.hasOwn(drafts, "write-actions");
  const desiredWrites = drafts["write-actions"] === null ? writeSetting?.baseline : drafts["write-actions"];
  const enablesWrites = writesDrafted && writeSetting?.effective === false && desiredWrites === true;
  const change = (key: string, value: Draft): void => {
    setDrafts((current) => ({ ...current, [key]: value }));
    if (key === "write-actions") setWritesConfirmed(false);
  };
  const save = async (): Promise<void> => {
    const csrfToken = snapshot?.csrf_token ?? dashboard?.csrf_token;
    if (!snapshot || !csrfToken) {
      setError("Dashboard controls are unavailable because no request token was issued.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const next = await updateConfiguration(snapshot.revision, drafts, csrfToken, writesConfirmed);
      setSnapshot(next);
      setDrafts({});
      setWritesConfirmed(false);
      onChanged();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : "Configuration could not be saved.");
    } finally {
      setBusy(false);
    }
  };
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
          <span className="eyebrow">Runtime configuration</span>
          <h2 id="configuration-heading">{sections[section].title}</h2>
          <p>{sections[section].description}</p>
        </div>
        <Chip criticality="information" value="Overrides enabled" />
      </div>
      {error && (
        <div className="notification negative" role="alert">
          <strong>Configuration unavailable</strong>
          <span>{error}</span>
        </div>
      )}
      <div className="configuration-table" role="table" aria-label={`${sections[section].title} settings`}>
        <div className="configuration-table__header" role="row">
          <span role="columnheader">Configuration</span>
          <span role="columnheader">Deployment default</span>
          <span role="columnheader">Override</span>
        </div>
        {settings.map((setting) => {
          const hasDraft = Object.hasOwn(drafts, setting.key);
          let value: Draft | undefined = drafts[setting.key];
          if (!hasDraft) {
            value = undefined;
            if (isDraft(setting.override)) value = setting.override;
          }
          return (
            <div className="configuration-row" role="row" key={setting.key}>
              <div role="cell">
                <strong>{setting.label}</strong>
                <small>{setting.description}</small>
              </div>
              <div className="configuration-baseline" role="cell">
                {displayValue(setting, setting.baseline)}
              </div>
              <div role="cell">
                {setting.editable ? (
                  <SettingControl setting={setting} value={value} onChange={(next) => change(setting.key, next)} />
                ) : (
                  <span className="configuration-locked">Locked · {displayValue(setting, setting.effective)}</span>
                )}
              </div>
            </div>
          );
        })}
      </div>
      {!snapshot && !error && (
        <div className="loading-state" role="status">
          <span className="loading-indicator" aria-hidden="true" />
          <span>Loading configuration</span>
        </div>
      )}
      {snapshot && settings.length === 0 && (
        <div className="empty-state">
          <h3>No {section} settings published</h3>
        </div>
      )}
      {dirtyCount > 0 && (
        <div className="configuration-save-bar">
          <div>
            {enablesWrites && (
              <label>
                <input
                  type="checkbox"
                  checked={writesConfirmed}
                  onChange={(event) => setWritesConfirmed(event.target.checked)}
                />{" "}
                I understand this enables external GitHub changes
              </label>
            )}
            <span>
              {dirtyCount} unsaved {dirtyCount === 1 ? "change" : "changes"}
            </span>
          </div>
          <div className="configuration-save-bar__actions">
            <Button
              importance="secondary"
              disabled={busy}
              onClick={() => {
                setDrafts({});
                setWritesConfirmed(false);
              }}
            >
              Cancel
            </Button>
            <Button
              importance="primary"
              loading={busy}
              disabled={enablesWrites && !writesConfirmed}
              onClick={() => void save()}
            >
              Save changes
            </Button>
          </div>
        </div>
      )}
    </section>
  );
};

export default ConfigurationPage;

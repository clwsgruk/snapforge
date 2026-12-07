import "@monitor/components/navigation.css";
import { SideNavigation, type NavRoot } from "@canonical/react-ds-app";

import { AppLink } from "@monitor/app/router";

const activeNavigationURL = (currentUrl: string): string => {
  if (currentUrl.startsWith("/workflows")) return "/workflows";

  if (currentUrl.startsWith("/audit-log")) return "/audit-log";

  return currentUrl;
};

export const Navigation = ({ currentUrl, version }: { currentUrl: string; version?: string }): React.JSX.Element => {
  const activeUrl = activeNavigationURL(currentUrl);

  const root: NavRoot = {
    key: "monitor-navigation",
    items: [
      {
        key: "primary",
        items: [
          { url: "/", label: "Dashboard", icon: "home" },
          { url: "/workflows", label: "Operations", icon: "status" },
          { url: "/agent-runs", label: "Agent Runs", icon: "terminal" },
          { url: "/audit-log", label: "Audit log", icon: "clipboard-list" },
          { url: "/analytics", label: "Analytics", icon: "statistics" },
        ],
      },
    ],
  };

  return (
    <div className="navigation-shell">
      <SideNavigation
        applicationName="Snapforge"
        brand={<img alt="" className="snapforge-tag" src="/branding/snapforge-tag.svg" />}
        className="monitor-navigation"
        currentUrl={activeUrl}
        defaultExpanded={window.innerWidth > 768}
        LinkComponent={AppLink}
        root={root}
      />
      {version && (
        <span className="navigation-shell__version" title={version}>
          <span className="monitor-visually-hidden">Application version </span>
          {version.slice(0, 8)}
        </span>
      )}
    </div>
  );
};

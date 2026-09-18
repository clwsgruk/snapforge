import "@monitor/components/navigation.css";
import { SideNavigation, type NavItem } from "@canonical/react-ds-app";
import { Badge } from "@canonical/react-ds-global";

import { AppLink } from "@monitor/app/router";

type NavigationProps = {
  failedCount: number;
  reviewCount: number;
  configurationErrorCount: number;
  currentUrl: string;
};

const countBadge = (value: number, criticality?: "error" | "warning"): React.ReactNode =>
  value > 0 ? <Badge criticality={criticality} value={value} /> : undefined;

const activeNavigationURL = (currentUrl: string): string => {
  if (currentUrl.startsWith("/configuration")) return "/configuration/harness";

  if (currentUrl.startsWith("/workflows")) return "/workflows";

  if (currentUrl.startsWith("/audit-log")) return "/audit-log";

  return currentUrl;
};

export const Navigation = ({
  failedCount,
  reviewCount,
  configurationErrorCount,
  currentUrl,
}: NavigationProps): React.JSX.Element => {
  const activeUrl = activeNavigationURL(currentUrl);

  const root: NavItem = {
    key: "monitor-navigation",
    label: "Monitor sections",
    items: [
      {
        key: "primary",
        label: "Operations",
        items: [
          {
            url: "/",
            label: "Dashboard",
            icon: "home",
            slot: countBadge(reviewCount, "warning"),
          },
          { url: "/workflows", label: "Snapforge runs", icon: "status", slot: countBadge(failedCount, "error") },
          { url: "/audit-log", label: "Audit log", icon: "clipboard-list" },
          { url: "/analytics", label: "Analytics", icon: "statistics" },
        ],
      },
    ],
  };

  const footerRoot: NavItem = {
    key: "monitor-navigation-footer",
    label: "Application settings",
    items: [
      {
        key: "settings",
        label: "Administration",
        items: [
          {
            url: "/configuration/harness",
            label: "Settings",
            icon: "settings",
            slot: countBadge(configurationErrorCount, "error"),
          },
        ],
      },
    ],
  };

  return (
    <SideNavigation
      applicationName="Snapforge"
      brand={<img alt="" className="snapforge-tag" src="/branding/snapforge-tag.svg" />}
      className="monitor-navigation"
      currentUrl={activeUrl}
      defaultExpanded={window.innerWidth > 768}
      footerRoot={footerRoot}
      LinkComponent={AppLink}
      root={root}
    />
  );
};

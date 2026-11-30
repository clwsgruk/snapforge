import "@monitor/components/navigation.css";
import { SideNavigation, type NavItem } from "@canonical/react-ds-app";
import { Badge } from "@canonical/react-ds-global";

import { AppLink } from "@monitor/app/router";

type NavigationProps = {
  failedCount: number;
  reviewCount: number;
  currentUrl: string;
};

const countBadge = (value: number, criticality?: "error" | "warning"): React.ReactNode =>
  value > 0 ? <Badge criticality={criticality} value={value} /> : undefined;

const activeNavigationURL = (currentUrl: string): string => {
  if (currentUrl.startsWith("/workflows")) return "/workflows";

  if (currentUrl.startsWith("/audit-log")) return "/audit-log";

  return currentUrl;
};

export const Navigation = ({ failedCount, reviewCount, currentUrl }: NavigationProps): React.JSX.Element => {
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
          { url: "/workflows", label: "Operations", icon: "status", slot: countBadge(failedCount, "error") },
          { url: "/audit-log", label: "Audit log", icon: "clipboard-list" },
          { url: "/analytics", label: "Analytics", icon: "statistics" },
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
      LinkComponent={AppLink}
      root={root}
    />
  );
};

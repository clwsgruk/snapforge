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

export const Navigation = ({ failedCount, reviewCount, currentUrl }: NavigationProps): React.JSX.Element => {
  const activeUrl = currentUrl.startsWith("/configuration") ? "/configuration/harness" : currentUrl;
  const root: NavItem = {
    key: "monitor-navigation",
    label: "Monitor sections",
    items: [
      {
        key: "primary",
        items: [
          {
            url: "/",
            label: "Action centre",
            icon: "home",
            slot: countBadge(reviewCount, "warning"),
          },
          { url: "/workflows", label: "Workflows", icon: "status", slot: countBadge(failedCount, "error") },
          {
            url: "/configuration/harness",
            label: "Configuration",
            icon: "settings",
          },
        ],
      },
    ],
  };

  return (
    <SideNavigation
      applicationName="Snapcrafters Monitor"
      brand={<span className="brand-mark">S</span>}
      className="monitor-navigation"
      currentUrl={activeUrl}
      defaultExpanded={window.innerWidth > 768}
      LinkComponent={AppLink}
      root={root}
    />
  );
};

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
          { url: "/workflows", label: "Snapforge runs", icon: "status", slot: countBadge(failedCount, "error") },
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
        items: [{ url: "/configuration/harness", label: "Settings", icon: "settings" }],
      },
    ],
  };

  return (
    <SideNavigation
      applicationName="Snapforge"
      brand={<span className="brand-mark">S</span>}
      className="monitor-navigation"
      currentUrl={activeUrl}
      defaultExpanded={window.innerWidth > 768}
      footerRoot={footerRoot}
      LinkComponent={AppLink}
      root={root}
    />
  );
};

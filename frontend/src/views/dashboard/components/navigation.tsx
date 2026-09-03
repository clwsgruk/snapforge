import { SideNavigation, type NavItem } from "@canonical/react-ds-app";
import { Badge } from "@canonical/react-ds-global";
import { useEffect, useState } from "react";

type NavigationProps = {
  serviceHealth: string;
  failedCount: number;
  reviewCount: number;
};

const countBadge = (value: number, criticality?: "error" | "warning"): React.ReactNode =>
  value > 0 ? <Badge criticality={criticality} value={value} /> : undefined;

export const Navigation = ({ serviceHealth, failedCount, reviewCount }: NavigationProps): React.JSX.Element => {
  const [currentUrl, setCurrentUrl] = useState(() => window.location.hash || "#overview");

  useEffect(() => {
    const updateCurrentUrl = (): void => setCurrentUrl(window.location.hash || "#overview");
    window.addEventListener("hashchange", updateCurrentUrl);
    return (): void => window.removeEventListener("hashchange", updateCurrentUrl);
  }, []);

  const root: NavItem = {
    key: "monitor-navigation",
    label: "Monitor sections",
    items: [
      {
        key: "primary",
        items: [
          {
            url: "#overview",
            label: "Overview",
            slot: (
              <span className="navigation-health">
                <span className={`health-dot health-dot--${serviceHealth}`} />
                <span className="capitalized">{serviceHealth}</span>
              </span>
            ),
          },
          { url: "#workflows", label: "Workflows", slot: countBadge(failedCount, "error") },
          { url: "#activity", label: "Activity" },
          { url: "#automation", label: "Automation", slot: countBadge(reviewCount, "warning") },
        ],
      },
    ],
  };

  return (
    <SideNavigation
      applicationName="Snapcrafters Monitor"
      brand={<span className="brand-mark">S</span>}
      className="monitor-navigation"
      currentUrl={currentUrl}
      root={root}
    />
  );
};

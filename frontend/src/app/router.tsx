import { useEffect, useState, type AriaAttributes, type MouseEvent, type ReactNode } from "react";

import { withRevision } from "@monitor/app/revision-url";
import { isNumber } from "@monitor/lib/json";

type RouteLocation = Pick<Location, "pathname" | "search">;

type AppLinkProps = {
  href?: string;
  className?: string;
  title?: string;
  onNavigate?: () => void;
  followHref?: (path: string) => void;
  "aria-label"?: string;
  children?: ReactNode;
  "aria-current"?: AriaAttributes["aria-current"];
};

const readLocation = (): RouteLocation => ({
  pathname: window.location.pathname,
  search: window.location.search,
});

type DetailEntry = { listDistance: number; previous: string };

const currentPath = (): string => window.location.pathname + window.location.search;

const changeLocation = (path: string, entry: DetailEntry | null, replace = false): void => {
  const href = withRevision(path);

  if (currentPath() === href) return;

  const previousPath = window.location.pathname;

  if (replace) window.history.replaceState(entry, "", href);
  else window.history.pushState(entry, "", href);

  window.dispatchEvent(new PopStateEvent("popstate"));

  if (previousPath !== window.location.pathname) window.scrollTo({ top: 0 });
};

export const navigate = (path: string): void => changeLocation(path, null);

// Only entries opened from a list carry a distance back to it. A bookmarked detail
// uses its route's index URL so dismissing it cannot leave the dashboard.
const detailDistance = (): number => {
  const distance: unknown = window.history.state?.listDistance;

  return isNumber(distance) && Number.isSafeInteger(distance) && distance > 0 ? distance : 0;
};

export const openHistoryRow = (path: string): void =>
  changeLocation(path, { listDistance: 1, previous: currentPath() });

export const followDetail = (path: string): void => {
  const distance = detailDistance();

  changeLocation(path, { listDistance: distance ? distance + 1 : 0, previous: currentPath() });
};

export const returnToDetail = (path: string): void => {
  if (window.history.state?.previous === withRevision(path)) window.history.back();
  else followDetail(path);
};

export const closeHistory = (indexPath: string): void => {
  const distance = detailDistance();

  if (distance) window.history.go(-distance);
  else changeLocation(indexPath, null, true);
};

export const AppLink = ({
  href = "/",
  children,
  onNavigate,
  followHref = navigate,
  ...props
}: AppLinkProps): React.JSX.Element => {
  const follow = (event: MouseEvent<HTMLAnchorElement>): void => {
    const modified = event.metaKey || event.ctrlKey || event.shiftKey || event.altKey;

    if (event.button !== 0 || modified) return;

    const destination = new URL(href, window.location.href);

    if (destination.origin !== window.location.origin) return;

    event.preventDefault();
    onNavigate?.();
    followHref(`${destination.pathname}${destination.search}${destination.hash}`);
  };

  return (
    <a href={withRevision(href)} {...props} onClick={follow}>
      {children}
    </a>
  );
};

export const useLocation = (): RouteLocation => {
  const [location, setLocation] = useState(readLocation);

  useEffect(() => {
    const update = (): void => setLocation(readLocation());

    window.addEventListener("popstate", update);

    return (): void => window.removeEventListener("popstate", update);
  }, []);

  return location;
};

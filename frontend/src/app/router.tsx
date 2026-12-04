import { useEffect, useState, type AriaAttributes, type MouseEvent, type ReactNode } from "react";

import { withRevision } from "@monitor/app/revision-url";

type RouteLocation = Pick<Location, "pathname" | "search">;

type AppLinkProps = {
  href?: string;
  className?: string;
  title?: string;
  onNavigate?: () => void;
  "aria-label"?: string;
  children?: ReactNode;
  "aria-current"?: AriaAttributes["aria-current"];
};

const readLocation = (): RouteLocation => ({
  pathname: window.location.pathname,
  search: window.location.search,
});

export const navigate = (path: string): void => {
  const href = withRevision(path);

  if (`${window.location.pathname}${window.location.search}` === href) return;

  const previousPath = window.location.pathname;

  window.history.pushState(null, "", href);
  window.dispatchEvent(new PopStateEvent("popstate"));

  if (previousPath !== window.location.pathname) window.scrollTo({ top: 0 });
};

export const AppLink = ({ href = "/", children, onNavigate, ...props }: AppLinkProps): React.JSX.Element => {
  const follow = (event: MouseEvent<HTMLAnchorElement>): void => {
    const modified = event.metaKey || event.ctrlKey || event.shiftKey || event.altKey;

    if (event.button !== 0 || modified) return;

    const destination = new URL(href, window.location.href);

    if (destination.origin !== window.location.origin) return;

    event.preventDefault();
    onNavigate?.();
    navigate(`${destination.pathname}${destination.search}${destination.hash}`);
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

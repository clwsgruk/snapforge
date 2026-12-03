// Preserve the displayed dashboard revision across same-origin links and API requests.
export const withRevision = (
  href: string,
  revision = new URLSearchParams(window.location.search).get("revision"),
): string => {
  if (revision === null) return href;

  const url = new URL(href, window.location.href);

  if (url.origin !== window.location.origin) return href;

  url.searchParams.set("revision", revision);

  return url.pathname + url.search + url.hash;
};

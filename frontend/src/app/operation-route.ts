export const expandedOperationID = (pathname: string): string | null => {
  const prefix = ["/workflows/operations/", "/workflows/runs/", "/audit-log/runs/"].find((candidate) =>
    pathname.startsWith(candidate),
  );

  if (!prefix) return null;

  const encoded = pathname.slice(prefix.length).split("/")[0];

  if (!encoded) return null;

  try {
    return decodeURIComponent(encoded);
  } catch {
    return null;
  }
};

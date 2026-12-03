export const dashboardDetailURL = (cardID: string | null, operationID?: string, expanded = false): string => {
  const query = new URLSearchParams();

  if (cardID) query.set("action", cardID);

  if (operationID) query.set("operation", operationID);

  if (operationID && expanded) query.set("display", "full");

  return query.size ? `/?${query}` : "/";
};

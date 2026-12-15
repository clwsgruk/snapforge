export const timestamp = (value: string | undefined): number | undefined => {
  if (!value) return undefined;

  const parsed = Date.parse(value);

  return Number.isNaN(parsed) ? undefined : parsed;
};

export const newestFirst = (left: string, right: string): number =>
  (timestamp(right) ?? -Infinity) - (timestamp(left) ?? -Infinity) || 0;

export const relativeTime = (value?: string): string => {
  if (!value) return "—";

  const parsed = timestamp(value);

  if (parsed === undefined) return value;

  const minutes = Math.max(0, Math.round((Date.now() - parsed) / 60_000));

  if (minutes < 1) return "just now";

  if (minutes < 60) return `${minutes}m ago`;

  const hours = Math.round(minutes / 60);

  if (hours < 48) return `${hours}h ago`;

  return new Intl.DateTimeFormat(undefined, {
    dateStyle: "medium",
    timeStyle: "short",
    hour12: false,
  }).format(new Date(parsed));
};

export const humanize = (value: string): string => {
  const words = value.replaceAll(/[._-]+/g, " ").trim();

  return words ? words[0].toUpperCase() + words.slice(1) : "Not recorded";
};

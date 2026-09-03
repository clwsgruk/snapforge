export const roleLabel = (role: string): string =>
  ({
    update: "Update",
    "release-to-candidate": "Release to candidate",
    "promote-to-stable": "Promote to stable",
    "pull-request": "Pull request",
  })[role] ?? role;

export const relativeTime = (value?: string): string => {
  if (!value) return "—";
  const timestamp = Date.parse(value);
  if (Number.isNaN(timestamp)) return value;
  const minutes = Math.max(0, Math.round((Date.now() - timestamp) / 60_000));
  if (minutes < 1) return "just now";
  if (minutes < 60) return `${minutes}m ago`;
  const hours = Math.round(minutes / 60);
  if (hours < 48) return `${hours}h ago`;
  return new Intl.DateTimeFormat(undefined, {
    dateStyle: "medium",
    timeStyle: "short",
    hour12: false,
  }).format(new Date(timestamp));
};

export const clockTime = (value: number | null): string =>
  value === null
    ? "—"
    : new Intl.DateTimeFormat(undefined, {
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
        hour12: false,
      }).format(value);

export const countdown = (target: number | null, now: number): string => {
  if (target === null) return "scheduling…";
  const seconds = Math.max(0, Math.ceil((target - now) / 1_000));
  if (seconds === 0) return "now";
  const minutes = Math.floor(seconds / 60);
  const remainder = seconds % 60;
  return minutes > 0 ? `${minutes}m ${remainder.toString().padStart(2, "0")}s` : `${seconds}s`;
};

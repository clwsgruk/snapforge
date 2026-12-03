const dateFormat = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  year: "numeric",
  hour: "2-digit",
  minute: "2-digit",
  timeZone: "UTC",
});

export const AnalyticsTime = ({ value }: { value: string }): React.JSX.Element => {
  const date = new Date(value);

  if (Number.isNaN(date.getTime())) return <span>Time unavailable</span>;

  return (
    <time dateTime={value} title={value}>
      {dateFormat.format(date)} UTC
    </time>
  );
};

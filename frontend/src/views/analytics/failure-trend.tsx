import type { Group } from "./analytics-types";

export const FailureTrend = ({ days }: { days: Group[] }): React.JSX.Element => {
  const peak = Math.max(1, ...days.map((day) => day.jobs));
  const step = 560 / Math.max(1, days.length);
  const midpoint = Math.floor(days.length / 2);

  return (
    <svg
      className="analytics-trend-chart"
      viewBox="0 0 600 190"
      role="img"
      aria-labelledby="failure-trend-title failure-trend-description"
    >
      <title id="failure-trend-title">Distinct matching failed jobs per UTC day</title>
      <desc id="failure-trend-description">{days.map((day) => `${day.key}: ${day.jobs} jobs`).join("; ")}</desc>
      <line x1="30" x2="590" y1="155" y2="155" className="analytics-chart-axis" />
      <line x1="30" x2="590" y1="25" y2="25" className="analytics-chart-guide" />
      <text x="22" y="159" textAnchor="end">
        0
      </text>
      <text x="22" y="29" textAnchor="end">
        {peak}
      </text>
      {days.map((day, index) => {
        const height = (day.jobs / peak) * 130;
        const x = 30 + index * step;
        const labeled = index === 0 || index === midpoint || index === days.length - 1;

        return (
          <g key={day.key}>
            <title>
              {day.key}: {day.jobs} jobs, {day.matches} matches
            </title>
            <rect
              x={x + 1}
              y={155 - height}
              width={Math.max(0.5, step - 2)}
              height={height}
              className="analytics-chart-bar"
            />
            {labeled && (
              <text x={x + step / 2} y="177" textAnchor={index === 0 ? "start" : "end"}>
                {day.key.slice(5)}
              </text>
            )}
          </g>
        );
      })}
    </svg>
  );
};

import { Icon } from "@canonical/react-ds-global";
import { useRef, type ReactNode } from "react";

import { TableDetailButton } from "@monitor/components/table-detail-button";
import { TableSurface } from "@monitor/components/table-surface";
import { relativeTime } from "@monitor/lib/format";
import "@monitor/components/history-table.css";

export const HistoryTable = ({
  label,
  columns,
  id,
  children,
}: {
  label: string;
  columns: string[];
  id?: string;
  children: ReactNode;
}): React.JSX.Element => (
  <TableSurface className="history-table-surface">
    <table className="monitor-table history-table" aria-label={label} id={id} tabIndex={-1}>
      <thead>
        <tr>
          {columns.map((name) => (
            <th scope="col" key={name}>
              {name}
            </th>
          ))}
        </tr>
      </thead>
      <tbody>{children}</tbody>
    </table>
  </TableSurface>
);

export const HistoryCell = ({
  label,
  children,
  secondary,
}: {
  label: string;
  children: ReactNode;
  secondary?: ReactNode;
}): React.JSX.Element => (
  <td>
    <span className="history-cell-label" aria-hidden="true">
      {label}
    </span>
    {children}
    {secondary && <small className="history-secondary">{secondary}</small>}
  </td>
);

const utcClock = new Intl.DateTimeFormat("en-GB", { timeZone: "UTC", hour: "2-digit", minute: "2-digit" });

export const HistoryRow = ({
  id,
  title,
  context,
  label,
  rowLabel,
  selected,
  onOpen,
  children,
  timestamp,
  timeLabel,
}: {
  id: string;
  title: string;
  context: string;
  label: string;
  rowLabel?: string;
  selected: boolean;
  onOpen: () => void;
  children: ReactNode;
  timestamp: string;
  timeLabel: string;
}): React.JSX.Element => {
  const button = useRef<HTMLButtonElement>(null);
  const instant = Date.parse(timestamp);

  const open = (): void => {
    button.current?.focus({ preventScroll: true });
    onOpen();
  };

  return (
    <tr
      className={`detail-row${selected ? " is-selected" : ""}`}
      aria-label={rowLabel}
      onClick={(event) => {
        if (event.target instanceof Element && event.target.closest("a, button, input, select, textarea, summary"))
          return;

        open();
      }}
    >
      <td>
        <TableDetailButton
          ref={button}
          id={`history-row-${id}`}
          aria-haspopup="dialog"
          aria-label={label}
          onClick={open}
        >
          {title}
        </TableDetailButton>
        <small className="history-secondary">{context}</small>
      </td>
      {children}
      <td className="history-time">
        <span className="history-cell-label" aria-hidden="true">
          {timeLabel}
        </span>
        <time dateTime={timestamp} title={timestamp}>
          {relativeTime(timestamp)}
          {Number.isFinite(instant) && <small className="history-secondary">{utcClock.format(instant)} UTC</small>}
        </time>
        <span className="history-chevron" aria-hidden="true">
          <Icon icon="chevron-right" />
        </span>
      </td>
    </tr>
  );
};

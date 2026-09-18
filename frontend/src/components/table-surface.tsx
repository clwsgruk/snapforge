import type { ReactNode } from "react";

import "@monitor/components/table-surface.css";

// Columns and row composition stay with the feature; this surface owns scrolling
// and the common monitor-table presentation for the native table inside it.
export const TableSurface = ({
  children,
  className = "",
}: {
  children: ReactNode;
  className?: string;
}): React.JSX.Element => <div className={`table-surface ${className}`}>{children}</div>;

import type { ReactNode } from "react";

import "@monitor/views/workflows/workflow-notice.css";

export const WorkflowNotice = ({
  children,
  className,
  tone,
}: {
  children: ReactNode;
  className: string;
  tone: "information" | "warning" | "error";
}): React.JSX.Element => <div className={`workflow-notice workflow-notice--${tone} ${className}`}>{children}</div>;

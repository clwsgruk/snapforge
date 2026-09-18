import type { ReactNode } from "react";

import "@monitor/views/workflows/workflow-facts.css";

export const WorkflowFacts = ({
  children,
  className,
}: {
  children: ReactNode;
  className: string;
}): React.JSX.Element => <dl className={`workflow-facts ${className}`}>{children}</dl>;

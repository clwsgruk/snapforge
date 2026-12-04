import "@monitor/components/page-header.css";
import type { ReactNode } from "react";

export type PageHeading = {
  title: string;
  summary: string;
};

type PageHeaderProps = PageHeading & { refreshing: boolean; children?: ReactNode };

export const PageHeader = ({ title, summary, refreshing, children }: PageHeaderProps): React.JSX.Element => (
  <header className="app-header">
    <div className="app-header__title">
      <h1>{title}</h1>
      <div className="app-header__metadata">
        <span className="app-header__summary">{summary}</span>
      </div>
    </div>
    {children}
    {refreshing && (
      <div
        aria-label="Refreshing dashboard data"
        aria-valuetext="Refreshing"
        className="refresh-progress"
        role="progressbar"
      >
        <span />
      </div>
    )}
  </header>
);

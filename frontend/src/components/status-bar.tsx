import "@monitor/components/status-bar.css";

export const StatusBar = ({ version }: { version?: string }): React.JSX.Element => (
  <footer aria-label="Application version" className="status-bar" role="contentinfo">
    {version?.slice(0, 8)}
  </footer>
);

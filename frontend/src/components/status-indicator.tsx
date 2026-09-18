import "@monitor/components/status-indicator.css";

type StatusIndicatorProps = {
  tone: "success" | "warning" | "error" | "information";
  label: string;
};

// A passive status label; the text carries meaning independently of the dot.
export const StatusIndicator = ({ tone, label }: StatusIndicatorProps): React.JSX.Element => (
  <span className={`status-indicator status-indicator--${tone}`}>
    <span className="status-indicator__label">{label}</span>
  </span>
);

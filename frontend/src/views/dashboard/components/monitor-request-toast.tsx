import "@monitor/views/dashboard/components/monitor-request-toast.css";
import { useEffect, useState } from "react";

export const MonitorRequestToast = ({ requestID }: { requestID: string }): React.JSX.Element | null => {
  const [expired, setExpired] = useState(false);
  const [hovered, setHovered] = useState(false);

  useEffect(() => {
    if (hovered) return undefined;

    const timer = window.setTimeout(() => setExpired(true), 8_000);

    return (): void => window.clearTimeout(timer);
  }, [hovered]);

  if (expired) return null;

  return (
    <p className="monitor-request-toast" onMouseEnter={() => setHovered(true)} onMouseLeave={() => setHovered(false)}>
      <strong>Monitor requested</strong>
      <code>{requestID}</code>
    </p>
  );
};

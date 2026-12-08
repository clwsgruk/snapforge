import { GitHubLink } from "@monitor/components/github-link";
import type { OperationReceipt } from "@monitor/lib/dashboard-types";
import { receiptRunURL, receiptURL } from "@monitor/views/workflows/lib/operation-graph";
import { humanize } from "@monitor/views/workflows/lib/operation-presentation";

export const ReceiptList = ({ receipts }: { receipts: OperationReceipt[] }): React.JSX.Element => (
  <ul className="operation-receipt-list">
    {receipts.map((receipt) => (
      <li key={`${receipt.effect}:${receipt.repository}:${receipt.recorded_at}:${receipt.number ?? receipt.url ?? ""}`}>
        <div>
          <strong>{humanize(receipt.effect)}</strong>
          <span>{receipt.repository}</span>
        </div>
        <div className="operation-receipt-list__links">
          <GitHubLink url={receiptURL(receipt)}>
            {receipt.effect === "staging" && receipt.url?.includes("/compare/")
              ? "View staged diff"
              : "Open recorded effect"}
            <span className="monitor-visually-hidden"> for {receipt.repository}</span>
          </GitHubLink>
          <GitHubLink url={receiptRunURL(receipt)}>
            Open target run attempt
            <span className="monitor-visually-hidden"> for {receipt.repository}</span>
          </GitHubLink>
        </div>
        <small>
          Recorded <time dateTime={receipt.recorded_at}>{receipt.recorded_at}</time>
          {receipt.number ? ` · #${receipt.number}` : ""}
        </small>
      </li>
    ))}
  </ul>
);

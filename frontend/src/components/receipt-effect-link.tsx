import { GitHubLink } from "@monitor/components/github-link";
import type { OperationReceipt } from "@monitor/lib/dashboard-types";
import { receiptURL } from "@monitor/lib/receipt";

function receiptLabel(receipt: OperationReceipt, url?: string): string {
  switch (receipt.effect) {
    case "cancel":
    case "rerun":
      return "Open target run attempt";
    case "pull-request":
      return "Open pull request";
    case "comment":
      return "Open comment thread";
    case "enable-workflow":
      return "Open workflow";
    case "staging":
      return url?.startsWith(`https://github.com/${receipt.repository}/compare/`)
        ? "View staged diff"
        : "Open staging branch";
    default:
      return "Open recorded effect";
  }
}

export const ReceiptEffectLink = ({ receipt }: { receipt: OperationReceipt }): React.JSX.Element => {
  const url = receiptURL(receipt);

  return (
    <GitHubLink url={url}>
      {receiptLabel(receipt, url)}
      <span className="monitor-visually-hidden"> for {receipt.repository}</span>
    </GitHubLink>
  );
};

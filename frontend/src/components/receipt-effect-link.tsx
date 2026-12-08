import { GitHubLink } from "@monitor/components/github-link";
import type { OperationReceipt } from "@monitor/lib/dashboard-types";
import { receiptURL } from "@monitor/views/workflows/lib/operation-graph";

export const ReceiptEffectLink = ({ receipt }: { receipt: OperationReceipt }): React.JSX.Element => {
  const url = receiptURL(receipt);

  const comparison =
    receipt.effect === "staging" && url?.startsWith(`https://github.com/${receipt.repository}/compare/`);

  return (
    <GitHubLink url={url}>
      {comparison ? "View staged diff" : "Open recorded effect"}
      <span className="monitor-visually-hidden"> for {receipt.repository}</span>
    </GitHubLink>
  );
};

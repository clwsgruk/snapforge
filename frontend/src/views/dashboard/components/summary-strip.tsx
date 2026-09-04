type SummaryStripProps = {
  repositories: number;
  failed: number;
  inProgress: number;
  needsReview: number;
};

const SummaryMetric = ({
  label,
  value,
  tone,
}: {
  label: string;
  value: number;
  tone?: "negative" | "information" | "caution";
}): React.JSX.Element => (
  <div className={`summary-metric${tone ? ` summary-metric--${tone}` : ""}`}>
    <span className="summary-metric__indicator" aria-hidden="true" />
    <span className="summary-metric__label">{label}</span>
    <strong className="summary-metric__value">{value.toLocaleString()}</strong>
  </div>
);

export const SummaryStrip = ({
  repositories,
  failed,
  inProgress,
  needsReview,
}: SummaryStripProps): React.JSX.Element => (
  <section className="summary-strip" id="overview" aria-label="Monitor summary">
    <SummaryMetric label="Repositories" value={repositories} />
    <SummaryMetric label="Failed GitHub workflows" tone="negative" value={failed} />
    <SummaryMetric label="Active Snapforge runs" tone="information" value={inProgress} />
    <SummaryMetric label="Needs review" tone="caution" value={needsReview} />
  </section>
);

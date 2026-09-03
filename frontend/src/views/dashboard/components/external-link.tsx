import { Icon } from "@monitor/views/dashboard/lib/canonical";

type ExternalLinkProps = {
  url?: string;
  label: string;
};

export const ExternalLink = ({ url, label }: ExternalLinkProps): React.JSX.Element =>
  url ? (
    <a href={url} target="_blank" rel="noopener noreferrer">
      {label} <Icon name="external-link" />
    </a>
  ) : (
    <>{label}</>
  );

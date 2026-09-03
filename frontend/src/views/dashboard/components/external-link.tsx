type ExternalLinkProps = {
  url?: string;
  label: string;
};

export const ExternalLink = ({ url, label }: ExternalLinkProps): React.JSX.Element =>
  url ? (
    <a href={url} target="_blank" rel="noopener noreferrer">
      {label} <span aria-hidden="true">↗</span>
    </a>
  ) : (
    <>{label}</>
  );

type ExternalLinkProps = {
  url?: string;
  label: string;
};

export const ExternalLink = ({ url, label }: ExternalLinkProps): React.JSX.Element =>
  url ? (
    <a className="app-link" href={url} target="_blank" rel="noopener noreferrer">
      {label}
    </a>
  ) : (
    <>{label}</>
  );

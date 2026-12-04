import { Icon } from "@canonical/react-ds-global";

import { AppLink } from "@monitor/app/router";
import "@monitor/components/table-pagination.css";

type KnownPages = { pageCount: number; onPageChange: (page: number) => void };
type LinkedPages = { previousHref?: string; nextHref?: string };
type PaginationProps = { label: string; resultsId: string; page: number; summary?: string } & (
  | KnownPages
  | LinkedPages
);

const PageArrow = ({
  direction,
  href,
  disabled,
  onActivate,
}: {
  direction: "previous" | "next";
  href?: string;
  disabled: boolean;
  onActivate: () => void;
}): React.JSX.Element => {
  const previous = direction === "previous";
  const label = previous ? "Previous page" : "Next page";
  const icon = <Icon icon={previous ? "chevron-left" : "chevron-right"} />;
  const props = { className: "table-pagination__arrow", "aria-label": label, title: label };

  if (href)
    return (
      <AppLink href={href} onNavigate={onActivate} {...props}>
        {icon}
      </AppLink>
    );

  return (
    <button type="button" disabled={disabled} onClick={onActivate} {...props}>
      {icon}
    </button>
  );
};

export const TablePagination = (props: PaginationProps): React.JSX.Element | null => {
  const { label, page, summary } = props;
  const known = "pageCount" in props;

  if (known ? props.pageCount <= 1 : !props.previousHref && !props.nextHref) return null;

  const changePage = (next: number): void => {
    const results = document.getElementById(props.resultsId);

    results?.focus({ preventScroll: true });
    results?.scrollIntoView({ block: "start" });

    if (known) props.onPageChange(next);
  };

  return (
    <nav className="table-pagination" aria-label={label}>
      {summary && <span className="table-pagination__summary">{summary}</span>}
      <div className="table-pagination__controls">
        {known ? (
          <label className="table-pagination__position">
            Page
            <select value={page} onChange={(event) => changePage(Number(event.target.value))}>
              {Array.from({ length: props.pageCount }, (_, index) => (
                <option key={index + 1} value={index + 1}>
                  {index + 1}
                </option>
              ))}
            </select>
            of {props.pageCount}
          </label>
        ) : (
          <span className="table-pagination__position" aria-current="page">
            Page {page}
          </span>
        )}
        <div className="table-pagination__arrows">
          <PageArrow
            direction="previous"
            href={known ? undefined : props.previousHref}
            disabled={known ? page <= 1 : !props.previousHref}
            onActivate={() => changePage(page - 1)}
          />
          <PageArrow
            direction="next"
            href={known ? undefined : props.nextHref}
            disabled={known ? page >= props.pageCount : !props.nextHref}
            onActivate={() => changePage(page + 1)}
          />
        </div>
      </div>
    </nav>
  );
};

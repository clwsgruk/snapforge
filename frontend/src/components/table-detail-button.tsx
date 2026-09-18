import type { ComponentProps } from "react";

import "@monitor/components/table-detail-button.css";

type TableDetailButtonProps = Pick<ComponentProps<"button">, "children" | "onClick" | "aria-label">;

export const TableDetailButton = (props: TableDetailButtonProps): React.JSX.Element => (
  <button type="button" className="table-detail-button" {...props} />
);

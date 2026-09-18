import type { ReactNode } from "react";

import "@monitor/components/filter-field.css";

// Native controls remain visible to callers so values and query behavior stay
// feature-owned. The installed Pragma packages do not include form fields.
export const FilterField = ({ label, children }: { label: string; children: ReactNode }): React.JSX.Element => (
  <label className="filter-field">
    <span>{label}</span>
    {children}
  </label>
);

export const EmptyTableRow = ({ children, columns }: { children: string; columns: number }): React.JSX.Element => (
  <tr className="empty-table-row">
    <td className="quiet-empty" colSpan={columns}>
      {children}
    </td>
  </tr>
);

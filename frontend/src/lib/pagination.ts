export const pageSize = 25;

export const positivePage = (value: string | null): number => {
  const parsed = Number(value);

  return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : 1;
};

export type ResultPage<T> = { rows: T[]; page: number; pageCount: number; total: number };

export const paginate = <T>(rows: readonly T[], requested: number): ResultPage<T> => {
  const pageCount = Math.max(1, Math.ceil(rows.length / pageSize));
  const page = Math.min(requested, pageCount);
  const start = (page - 1) * pageSize;

  return { rows: rows.slice(start, start + pageSize), page, pageCount, total: rows.length };
};

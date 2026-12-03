export const repositoryPattern = /^[A-Za-z0-9][A-Za-z0-9_.-]*\/[A-Za-z0-9][A-Za-z0-9_.-]*$/;

export const positiveInteger = (value: number | undefined): value is number =>
  value !== undefined && Number.isSafeInteger(value) && value > 0;

export const runURL = (repository: string, runID: number): string | undefined =>
  repositoryPattern.test(repository) && positiveInteger(runID)
    ? `https://github.com/${repository}/actions/runs/${runID}`
    : undefined;

export const attemptURL = (repository: string, runID: number, runAttempt: number | undefined): string | undefined => {
  const base = runURL(repository, runID);

  return base && positiveInteger(runAttempt) ? `${base}/attempts/${runAttempt}` : undefined;
};

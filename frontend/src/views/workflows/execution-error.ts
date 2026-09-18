const shorten = (value: string): string => (value.length > 180 ? `${value.slice(0, 179)}…` : value);

// conciseExecutionError translates durable-execution failures into an
// operator-facing explanation while the execution detail retains the original
// error as optional technical context.
export const conciseExecutionError = (error: string): string => {
  const singleLine = error.replaceAll(/\s+/g, " ").trim();

  const retry = singleLine.match(
    /^(?:DBOS Error \w+: )?Step ([\w.-]+) has exceeded its maximum of (\d+) retries:\s*(.*)$/,
  );

  if (retry) {
    const operation = retry[1].replaceAll(/[._-]+/g, " ");
    const title = operation[0].toUpperCase() + operation.slice(1);
    const reason = retry[3];

    if (reason.includes("workflow run is no longer the observed failed attempt")) {
      const conclusion = reason.match(/conclusion=([\w-]+)/)?.[1];
      const state = conclusion ? ` already ${conclusion}` : " no longer failed";
      const attempts = Number(retry[2]) + 1;

      return `Snapforge tried to request a GitHub rerun ${attempts} times, but the workflow was${state}. No GitHub rerun was started.`;
    }

    if (reason.includes("did not create expected fork")) {
      return `${title} failed after ${retry[2]} attempts. The authenticated GitHub account could not create the expected fork.`;
    }

    return shorten(`${title} failed after ${retry[2]} attempts. ${reason}`);
  }

  return shorten(singleLine.replace(/^DBOS Error \w+:\s*/, ""));
};

import type { Execution } from "@monitor/lib/dashboard-types";

export const descendantExecutions = (rootID: string, executions: Execution[]): Execution[] => {
  const descendants: Execution[] = [];
  const pending = [rootID];
  const visited = new Set(pending);

  while (pending.length > 0) {
    const parentID = pending.shift();

    for (const execution of executions) {
      if (execution.parent_id !== parentID || visited.has(execution.id)) continue;

      visited.add(execution.id);
      pending.push(execution.id);
      descendants.push(execution);
    }
  }

  return descendants;
};

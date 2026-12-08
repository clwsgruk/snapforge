import { useCallback } from "react";

import { usePolledResource } from "./use-polled-resource";

export function useEvidenceText(url: string | null): ReturnType<typeof usePolledResource<string>> {
  const read = useCallback(
    async (signal: AbortSignal) => {
      if (!url) throw new Error("Evidence unavailable");

      const response = await fetch(url, { signal });

      if (!response.ok) throw new Error("Evidence unavailable");

      return response.text();
    },
    [url],
  );

  return usePolledResource(url, read, "Evidence unavailable", null);
}

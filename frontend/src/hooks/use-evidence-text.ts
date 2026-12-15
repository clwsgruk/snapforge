import { usePolledResource } from "./use-polled-resource";

export function useEvidenceText(url: string | null): ReturnType<typeof usePolledResource<string>> {
  return usePolledResource(
    url,
    async (signal) => {
      if (!url) throw new Error("Evidence unavailable");

      const response = await fetch(url, { signal });

      if (!response.ok) throw new Error("Evidence unavailable");

      return response.text();
    },
    "Evidence unavailable",
    null,
  );
}

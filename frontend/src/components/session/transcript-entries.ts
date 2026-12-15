import type { SessionPatch } from "./session-record";

export type ToolCall = { detail: string; patches: SessionPatch[] };
export type TranscriptEntry =
  | { role: "Assistant" | "Session"; text: string }
  | { role: "Tool"; text: string; calls: ToolCall[] };

export function transcriptEntries(text: string, indented: boolean, patches: SessionPatch[]): TranscriptEntry[] {
  const turns: TranscriptEntry[] = [];
  const byCall = new Map<number, SessionPatch[]>();

  for (const patch of patches) {
    const group = byCall.get(patch.call);

    if (group) group.push(patch);
    else byCall.set(patch.call, [patch]);
  }

  let call = 0;

  for (const line of text.split("\n")) {
    const prior = turns.at(-1);

    const sessionNotice =
      line.startsWith("Retry after ") || ["[remaining events unavailable]", "[truncated]"].includes(line);

    if (indented && line.startsWith("\t") && prior?.role === "Tool") {
      prior.calls[prior.calls.length - 1].detail = line.slice(1);
    } else if (indented && line.startsWith("\t") && prior?.role === "Assistant") {
      prior.text += `\n${line.slice(1)}`;
    } else if (line.startsWith("Tool: ")) {
      const activity = line.slice(6);
      const current = { detail: "", patches: byCall.get(++call) ?? [] };

      if (prior?.role === "Tool" && prior.text === activity) prior.calls.push(current);
      else turns.push({ role: "Tool", text: activity, calls: [current] });
    } else if (line === "Assistant:" || line.startsWith("Assistant: ")) {
      turns.push({ role: "Assistant", text: line.slice(11) });
    } else if (!prior || prior.role === "Tool" || sessionNotice) {
      if (line.trim()) turns.push({ role: "Session", text: line });
    } else {
      prior.text += `\n${line}`;
    }
  }

  return turns.filter((entry) => entry.text.trim());
}

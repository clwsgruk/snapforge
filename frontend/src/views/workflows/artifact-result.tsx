import { useEffect, useState } from "react";

import type { ExecutionArtifact } from "@monitor/lib/dashboard-types";
import "@monitor/views/workflows/artifact-result.css";

const previewLimit = 256 * 1024;

type ArtifactResultProps = {
  artifact: ExecutionArtifact;
  size: string;
  workspace?: boolean;
  initiallyOpen?: boolean;
};

type Preview = { text: string; truncated: boolean; url: string };

const diffLineKind = (line: string): string => {
  if (/^(diff --git|index |--- |\+\+\+ )/.test(line)) return "meta";

  if (line.startsWith("@@")) return "hunk";

  if (line.startsWith("+")) return "addition";

  if (line.startsWith("-")) return "deletion";

  return "context";
};

const PatchPreview = ({ text, wrapped }: { text: string; wrapped: boolean }): React.JSX.Element => (
  <pre
    className={`artifact-preview__text artifact-preview__patch${wrapped ? "" : " artifact-preview__text--unwrapped"}`}
    aria-label="Patch preview"
  >
    <code>
      {text.split("\n").map((line, index) => (
        <span className={`diff-line diff-line--${diffLineKind(line)}`} key={index}>
          {line || " "}
        </span>
      ))}
    </code>
  </pre>
);

const artifactFilename = (artifact: ExecutionArtifact): string => {
  if (artifact.kind === "patch") return "proposed-change.diff";

  if (artifact.kind === "agent-log") return "agent.log";

  return "validation.log";
};

export const ArtifactResult = ({
  artifact,
  size,
  workspace = false,
  initiallyOpen = false,
}: ArtifactResultProps): React.JSX.Element => {
  const [open, setOpen] = useState(initiallyOpen);
  const [loaded, setPreview] = useState<Preview | null>(null);
  const [failure, setError] = useState<{ url: string; message: string } | null>(null);
  const preview = loaded?.url === artifact.url ? loaded : null;
  const error = failure?.url === artifact.url ? failure.message : null;
  const loading = open && !preview && !error;
  const [wrapped, setWrapped] = useState(true);
  const [copyLabel, setCopyLabel] = useState("Copy");

  useEffect(() => {
    if (!open) return undefined;

    const controller = new AbortController();

    const load = async (): Promise<void> => {
      try {
        const response = await fetch(artifact.url, {
          headers: { Accept: "text/plain", Range: `bytes=0-${previewLimit - 1}` },
          signal: controller.signal,
        });

        if (!response.ok) throw new Error(`Preview request failed (${response.status})`);

        const text = await response.text();
        const range = response.headers.get("Content-Range")?.match(/^bytes \d+-(\d+)\/(\d+)$/);

        if (!controller.signal.aborted)
          setPreview({ url: artifact.url, text, truncated: range ? Number(range[1]) + 1 < Number(range[2]) : false });
      } catch (cause) {
        if (!controller.signal.aborted)
          setError({
            url: artifact.url,
            message: cause instanceof Error ? cause.message : "Preview could not be loaded.",
          });
      }
    };

    void load();

    return (): void => controller.abort();
  }, [artifact.url, open]);

  const copy = async (): Promise<void> => {
    if (!preview) return;

    try {
      await navigator.clipboard.writeText(preview.text);
      setCopyLabel("Copied");
    } catch {
      setCopyLabel("Copy failed");
    }
  };

  return (
    <details
      open={open}
      className={`artifact-result artifact-result--${artifact.kind}`}
      onToggle={(event) => {
        if (event.currentTarget.open && error) {
          setPreview(null);
          setError(null);
        }

        setOpen(event.currentTarget.open);
      }}
    >
      <summary>
        <span>{artifact.label}</span>
        <small>{size}</small>
      </summary>
      <div className="artifact-preview">
        <div className="artifact-preview__toolbar">
          <a className="app-link artifact-preview__standalone" href={artifact.url} target="_blank" rel="noreferrer">
            Open standalone
          </a>
          {workspace && (
            <>
              <a className="app-link" href={artifact.url} download={artifactFilename(artifact)}>
                Download
              </a>
              <button type="button" onClick={() => void copy()} disabled={!preview}>
                {copyLabel}
              </button>
              <button type="button" aria-pressed={wrapped} onClick={() => setWrapped((current) => !current)}>
                Wrap lines
              </button>
            </>
          )}
        </div>
        {loading && <span className="artifact-preview__state">Loading preview…</span>}
        {error && (
          <span className="artifact-preview__state artifact-preview__state--error" role="alert">
            {error}
          </span>
        )}
        {preview &&
          (artifact.kind === "patch" ? (
            <PatchPreview text={preview.text} wrapped={wrapped} />
          ) : (
            <pre className={`artifact-preview__text${wrapped ? "" : " artifact-preview__text--unwrapped"}`}>
              {preview.text}
            </pre>
          ))}
        {preview?.truncated && (
          <p className="artifact-preview__state">Preview limited to 256 KiB. Open standalone for the complete file.</p>
        )}
      </div>
    </details>
  );
};

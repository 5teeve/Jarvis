import { useEffect, useRef, useState } from 'react';

import { api } from '../api';
import { useEvents } from '../events';
import { errorMessage, formatTime } from '../helpers';
import type { LogLine } from '../types';
import { useToast } from '../ui';

const MAX_LINES = 500;

export default function LogViewer({ projectId }: { projectId: string }) {
  const { subscribeLogs } = useEvents();
  const { toast } = useToast();
  const [lines, setLines] = useState<LogLine[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | undefined>();
  const seen = useRef(new Set<number>());
  const viewport = useRef<HTMLDivElement>(null);

  useEffect(() => {
    let active = true;
    seen.current = new Set<number>();
    const liveBuffer: LogLine[] = [];
    setLines([]);
    setError(undefined);
    setLoading(true);

    const mergeLines = (...groups: LogLine[][]): LogLine[] => {
      const bySeq = new Map<number, LogLine>();
      for (const group of groups) {
        for (const line of group) {
          bySeq.set(line.seq, line);
        }
      }
      return [...bySeq.values()].sort((a, b) => a.seq - b.seq).slice(-MAX_LINES);
    };

    const retainSeen = (retained: LogLine[]): void => {
      seen.current = new Set(retained.map((line) => line.seq));
    };

    const unsubscribe = subscribeLogs(projectId, (line) => {
      if (seen.current.has(line.seq)) return;
      seen.current.add(line.seq);
      liveBuffer.push(line);
      if (liveBuffer.length > MAX_LINES) liveBuffer.splice(0, liveBuffer.length - MAX_LINES);
      setLines((current) => {
        const merged = mergeLines(current, [line]);
        retainSeen(merged);
        return merged;
      });
    });

    void api
      .logs(projectId, { limit: MAX_LINES })
      .then((history) => {
        if (!active) return;
        const merged = mergeLines(history, liveBuffer);
        retainSeen(merged);
        liveBuffer.length = 0;
        setLines(merged);
      })
      .catch((cause: unknown) => {
        if (!active) return;
        const message = errorMessage(cause);
        setError(message);
        toast(message, 'error');
      })
      .finally(() => {
        if (active) setLoading(false);
      });

    return () => {
      active = false;
      unsubscribe();
    };
  }, [projectId, subscribeLogs, toast]);

  useEffect(() => {
    const element = viewport.current;
    if (!element) return;
    const atBottom = element.scrollHeight - element.scrollTop - element.clientHeight < 48;
    if (atBottom) element.scrollTop = element.scrollHeight;
  }, [lines]);

  return (
    <section aria-labelledby="logs-title">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h2 id="logs-title" className="text-md font-semibold">
          Journaux
        </h2>
        <p className="text-sm text-text-muted">Les 500 dernières lignes sont conservées.</p>
      </div>
      {error && (
        <p role="alert" className="mt-2 text-sm">
          Impossible de charger les journaux : {error}
        </p>
      )}
      <div
        ref={viewport}
        role="log"
        aria-label="Sortie du projet"
        aria-live="polite"
        aria-busy={loading || undefined}
        className="mt-3 h-96 overflow-auto rounded-panel border border-border bg-bg-base p-3 font-mono text-sm"
      >
        {loading ? (
          <p className="text-text-muted">Chargement des journaux…</p>
        ) : lines.length === 0 ? (
          <p className="text-text-muted">Aucune ligne de journal pour ce projet.</p>
        ) : (
          <ol className="flex flex-col gap-0.5">
            {lines.map((line) => (
              <li key={line.seq} className="flex gap-3 whitespace-pre-wrap break-all">
                <time dateTime={line.time} className="shrink-0 text-text-muted">
                  {formatTime(line.time)}
                </time>
                <span className="w-14 shrink-0 text-text-muted" aria-label={`Flux ${line.stream}`}>
                  {line.stream}
                </span>
                <span>{line.text}</span>
              </li>
            ))}
          </ol>
        )}
      </div>
    </section>
  );
}

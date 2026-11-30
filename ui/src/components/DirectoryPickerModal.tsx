import { useEffect, useRef, useState } from 'react';
import { api } from '../api';
import { errorMessage } from '../helpers';
import type { DirectoryEntry } from '../types';
import { Button, Modal } from '../ui';

const STORAGE_KEY = 'jarvis.lastProjectDir';

export function readLastProjectDir(): string | undefined {
  try { return sessionStorage.getItem(STORAGE_KEY) ?? undefined; } catch { return undefined; }
}

export function writeLastProjectDir(path: string): void {
  try { sessionStorage.setItem(STORAGE_KEY, path); } catch { /* ignore */ }
}

export interface DirectoryPickerModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  initialPath?: string;
  onSelect: (path: string) => void;
}

export function DirectoryPickerModal({ open, onOpenChange, initialPath, onSelect }: DirectoryPickerModalProps) {
  const [currentPath, setCurrentPath] = useState('');
  const [parent, setParent] = useState<string | null>(null);
  const [entries, setEntries] = useState<DirectoryEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | undefined>();
  const requestId = useRef(0);

  const load = async (path?: string, fallbacks: (string | undefined)[] = []) => {
    const id = ++requestId.current;
    setLoading(true);
    setError(undefined);
    try {
      const listing = await api.listDirectories(path);
      if (id !== requestId.current) return;
      setCurrentPath(listing.path);
      setParent(listing.parent);
      setEntries(listing.entries);
    } catch (cause: unknown) {
      if (id !== requestId.current) return;
      if (fallbacks.length > 0) {
        await load(fallbacks[0], fallbacks.slice(1));
        return;
      }
      // A failed path must never stay confirmable as the selected directory.
      setCurrentPath('');
      setParent(null);
      setEntries([]);
      setError(errorMessage(cause));
    } finally {
      if (id === requestId.current) setLoading(false);
    }
  };

  useEffect(() => {
    if (!open) {
      requestId.current += 1; // Ignore in-flight loads after closing.
      return;
    }
    // Ruling followed: spec wins over the plan skeleton — stored path, field, then API home.
    const stored = readLastProjectDir()?.trim();
    const field = initialPath?.trim();
    const starts: (string | undefined)[] = [
      ...new Set([stored, field].filter((path): path is string => Boolean(path))),
      undefined,
    ];
    void load(starts[0], starts.slice(1));
  }, [open, initialPath]);

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      title="Choisir un dossier"
      description="Naviguez dans l'arborescence puis sélectionnez le dossier du projet."
      footer={
        <>
          <Button variant="secondary" onClick={() => onOpenChange(false)}>Annuler</Button>
          <Button
            disabled={!currentPath || loading}
            onClick={() => {
              if (!currentPath) return;
              writeLastProjectDir(currentPath);
              onSelect(currentPath);
              onOpenChange(false);
            }}
          >
            Sélectionner ce dossier
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        <div className="flex items-center gap-2">
          <Button size="sm" variant="secondary" disabled={parent == null || loading} onClick={() => parent && void load(parent)}>
            Dossier parent
          </Button>
          <p className="min-w-0 truncate font-mono text-sm text-text-muted" title={currentPath}>{currentPath || '…'}</p>
        </div>
        {error && (
          <div className="flex items-center gap-2">
            <p role="alert" className="text-sm">{error}</p>
            <Button size="sm" variant="secondary" disabled={loading} onClick={() => void load()}>Revenir à l'accueil</Button>
          </div>
        )}
        <div className="max-h-72 overflow-auto rounded-control border border-border">
          {loading ? (
            <p className="p-3 text-sm text-text-muted" role="status">Chargement…</p>
          ) : entries.length === 0 ? (
            <p className="p-3 text-sm text-text-muted">Aucun sous-dossier.</p>
          ) : (
            <ul>
              {entries.map((entry) => (
                <li key={entry.path}>
                  <button
                    type="button"
                    className="action-motion w-full px-3 py-2 text-left text-sm hover:bg-bg-surface"
                    disabled={loading}
                    onClick={() => void load(entry.path)}
                  >
                    <span className="font-mono">{entry.name}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    </Modal>
  );
}

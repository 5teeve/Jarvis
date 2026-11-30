import { useEffect, useState, type FormEvent } from 'react';

import { dbApi } from '../dbApi';
import { errorMessage } from '../helpers';
import type {
  DatabaseConnection,
  DatabaseEngine,
  DatabaseInfo,
  ImportApplyInput,
  ImportMode,
} from '../types';
import { Button, Field, Input, Modal, inputClass, useToast } from '../ui';

const CHUNK_SIZE = 512 * 1024;

const ENGINE_LABELS: Record<DatabaseEngine, string> = {
  sqlite: 'SQLite',
  mysql: 'MySQL',
  postgres: 'PostgreSQL',
};

function downloadDump(name: string, dump: unknown): void {
  const text = typeof dump === 'string' ? dump : (JSON.stringify(dump, null, 2) ?? '');
  const url = URL.createObjectURL(new Blob([text], { type: 'application/json' }));
  const link = document.createElement('a');
  link.href = url;
  link.download = `${name}.json`;
  document.body.appendChild(link);
  link.click();
  link.remove();
  setTimeout(() => URL.revokeObjectURL(url), 0);
}

export default function DatabasesPanel({ projectId }: { projectId: string }) {
  const { toast } = useToast();
  const [connections, setConnections] = useState<DatabaseConnection[]>([]);
  const [selectedId, setSelectedId] = useState('');
  const [databases, setDatabases] = useState<DatabaseInfo[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | undefined>();
  const [listError, setListError] = useState<string | undefined>();
  const [busy, setBusy] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [newName, setNewName] = useState('');
  const [formError, setFormError] = useState<string | undefined>();
  const [deleteName, setDeleteName] = useState<string | undefined>();
  const [deleteConfirm, setDeleteConfirm] = useState('');
  const [deleteError, setDeleteError] = useState<string | undefined>();
  const [importOpen, setImportOpen] = useState(false);
  const [importTarget, setImportTarget] = useState('');
  const [importMode, setImportMode] = useState<ImportMode>('create');
  const [importConfirm, setImportConfirm] = useState('');
  const [importFile, setImportFile] = useState<File | undefined>();
  const [importError, setImportError] = useState<string | undefined>();
  const [progress, setProgress] = useState<number | undefined>();

  const selected = connections.find((connection) => connection.id === selectedId);

  useEffect(() => {
    let active = true;
    setLoading(true);
    void dbApi
      .list(projectId)
      .then((values) => {
        if (!active) return;
        setConnections(values);
        setSelectedId(values[0]?.id ?? '');
        setLoadError(undefined);
      })
      .catch((cause: unknown) => {
        if (!active) return;
        const message = errorMessage(cause);
        setLoadError(message);
        toast(message, 'error');
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [projectId, toast]);

  useEffect(() => {
    if (!selectedId) {
      setDatabases([]);
      return;
    }
    let active = true;
    setListError(undefined);
    void dbApi
      .listDatabases(selectedId)
      .then((values) => {
        if (active) setDatabases(values);
      })
      .catch((cause: unknown) => {
        if (!active) return;
        const message = errorMessage(cause);
        setListError(message);
        toast(message, 'error');
      });
    return () => {
      active = false;
    };
  }, [selectedId, toast]);

  const refresh = () => {
    if (!selectedId) return;
    void dbApi
      .listDatabases(selectedId)
      .then(setDatabases)
      .catch((cause: unknown) => toast(errorMessage(cause), 'error'));
  };

  const openCreate = () => {
    setNewName('');
    setFormError(undefined);
    setCreateOpen(true);
  };

  const create = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!selectedId || busy) return;
    const name = newName.trim();
    if (!name) {
      setFormError('Le nom de la base est requis.');
      return;
    }
    setBusy(true);
    setFormError(undefined);
    try {
      await dbApi.createDatabase(selectedId, name);
      setCreateOpen(false);
      toast('Base de données créée.');
      refresh();
    } catch (cause: unknown) {
      const message = errorMessage(cause);
      setFormError(message);
      toast(message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const openDelete = (name: string) => {
    setDeleteName(name);
    setDeleteConfirm('');
    setDeleteError(undefined);
  };

  const remove = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!selectedId || !deleteName || busy) return;
    if (deleteConfirm !== deleteName) return;
    setBusy(true);
    setDeleteError(undefined);
    try {
      await dbApi.deleteDatabase(selectedId, deleteName, deleteConfirm);
      setDeleteName(undefined);
      toast('Base de données supprimée.');
      refresh();
    } catch (cause: unknown) {
      const message = errorMessage(cause);
      setDeleteError(message);
      toast(message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const exportDatabase = async (name: string) => {
    if (!selectedId || busy) return;
    setBusy(true);
    try {
      const dump: unknown = await dbApi.exportDatabase(selectedId, name);
      downloadDump(name, dump);
      toast('Export terminé.');
    } catch (cause: unknown) {
      toast(errorMessage(cause), 'error');
    } finally {
      setBusy(false);
    }
  };

  const openImport = () => {
    setImportTarget('');
    setImportMode('create');
    setImportConfirm('');
    setImportFile(undefined);
    setImportError(undefined);
    setProgress(undefined);
    setImportOpen(true);
  };

  const runImport = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const target = importTarget.trim();
    if (!selectedId || !importFile || !target || busy) return;
    if (importMode === 'overwrite' && importConfirm !== target) return;
    setBusy(true);
    setImportError(undefined);
    setProgress(0);
    try {
      const buffer = await importFile.arrayBuffer();
      if (buffer.byteLength === 0) {
        throw new Error('Le fichier de dump est vide.');
      }
      const bytes = new Uint8Array(buffer);
      const sessionId = crypto.randomUUID();
      for (let offset = 0; offset < bytes.length; offset += CHUNK_SIZE) {
        const chunk = bytes.subarray(offset, Math.min(offset + CHUNK_SIZE, bytes.length));
        await dbApi.uploadChunk(selectedId, target, sessionId, chunk);
        setProgress(Math.round((Math.min(offset + CHUNK_SIZE, bytes.length) / bytes.length) * 100));
      }
      const input: ImportApplyInput = { mode: importMode, targetName: target };
      if (importMode === 'overwrite') input.confirmName = importConfirm;
      await dbApi.applyImport(selectedId, target, sessionId, input);
      setImportOpen(false);
      toast('Import terminé.');
      refresh();
    } catch (cause: unknown) {
      const message = errorMessage(cause);
      setImportError(message);
      toast(message, 'error');
    } finally {
      setProgress(undefined);
      setBusy(false);
    }
  };

  const importDisabled =
    !importFile ||
    !importTarget.trim() ||
    (importMode === 'overwrite' && importConfirm !== importTarget.trim());

  return (
    <section
      aria-labelledby="project-databases-title"
      className="rounded-panel border border-border bg-bg-surface p-4"
    >
      <h2 id="project-databases-title" className="text-md font-semibold">
        Bases de données
      </h2>
      <p className="mt-1 text-sm text-text-muted">
        Gérez les bases des connexions associées à ce projet.
      </p>

      {loadError && (
        <p role="alert" className="mt-3 text-sm">
          {loadError}
        </p>
      )}
      {loading ? (
        <p className="mt-3 text-sm text-text-muted">Chargement des connexions…</p>
      ) : !loadError && connections.length === 0 ? (
        <p className="mt-3 text-sm text-text-muted">
          Aucune connexion associée à ce projet. Ajoutez-en une depuis les réglages.
        </p>
      ) : !loadError ? (
        <>
          <div className="mt-4 flex flex-wrap items-end gap-3">
            <div className="min-w-48 flex-1">
              <Field label="Connexion" htmlFor="db-connection">
                <select
                  id="db-connection"
                  className={inputClass()}
                  value={selectedId}
                  disabled={busy}
                  onChange={(event) => setSelectedId(event.target.value)}
                >
                  {connections.map((connection) => (
                    <option key={connection.id} value={connection.id}>
                      {connection.name} ({ENGINE_LABELS[connection.engine]})
                    </option>
                  ))}
                </select>
              </Field>
            </div>
            <Button size="sm" variant="secondary" disabled={busy} onClick={refresh}>
              Actualiser
            </Button>
          </div>

          {listError && (
            <p role="alert" className="mt-3 text-sm">
              {listError}
            </p>
          )}

          <div className="mt-5">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <h3 className="font-semibold">Bases de {selected?.name ?? 'la connexion'}</h3>
              <div role="group" aria-label="Actions sur les bases" className="flex flex-wrap gap-2">
                <Button size="sm" variant="secondary" disabled={busy} onClick={openCreate}>
                  Créer
                </Button>
                <Button size="sm" variant="secondary" disabled={busy} onClick={openImport}>
                  Importer
                </Button>
              </div>
            </div>

            {!listError && databases.length === 0 ? (
              <p className="mt-3 text-sm text-text-muted">Aucune base sur cette connexion.</p>
            ) : !listError ? (
              <ul className="mt-3 flex flex-col gap-2">
                {databases.map((database) => (
                  <li
                    key={database.name}
                    className="flex flex-wrap items-center justify-between gap-3 rounded-panel border border-border bg-bg-base p-3"
                  >
                    <div>
                      <h4 className="font-mono font-semibold">{database.name}</h4>
                      <p className="mt-1 text-sm text-text-muted">
                        {database.tables} table{database.tables > 1 ? 's' : ''}
                      </p>
                    </div>
                    <div
                      role="group"
                      aria-label={`Actions pour ${database.name}`}
                      className="flex flex-wrap gap-2"
                    >
                      <Button
                        size="sm"
                        variant="secondary"
                        disabled={busy}
                        onClick={() => void exportDatabase(database.name)}
                      >
                        Exporter
                      </Button>
                      <Button
                        size="sm"
                        variant="danger"
                        disabled={busy}
                        onClick={() => openDelete(database.name)}
                      >
                        Supprimer
                      </Button>
                    </div>
                  </li>
                ))}
              </ul>
            ) : null}
          </div>
        </>
      ) : null}

      <Modal
        open={createOpen}
        onOpenChange={(open) => {
          setCreateOpen(open);
          if (!open) setFormError(undefined);
        }}
        title="Créer une base de données"
        description={`Sur la connexion « ${selected?.name ?? ''} ».`}
        footer={
          <>
            <Button variant="secondary" onClick={() => setCreateOpen(false)}>
              Annuler
            </Button>
            <Button type="submit" form="create-database-form" loading={busy}>
              Créer
            </Button>
          </>
        }
      >
        <form id="create-database-form" onSubmit={(event) => void create(event)}>
          {formError && (
            <p role="alert" className="mb-3 text-sm">
              {formError}
            </p>
          )}
          <Field
            label="Nom de la base"
            htmlFor="create-db-name"
            hint="Lettres, chiffres, tirets et tirets bas ; 64 caractères maximum."
            required
          >
            <Input
              id="create-db-name"
              value={newName}
              onChange={(event) => setNewName(event.target.value)}
            />
          </Field>
        </form>
      </Modal>

      <Modal
        open={deleteName !== undefined}
        onOpenChange={(open) => {
          if (!open) setDeleteName(undefined);
        }}
        title="Supprimer la base de données ?"
        description={`La base « ${deleteName ?? ''} » sera supprimée définitivement.`}
        footer={
          <>
            <Button variant="secondary" onClick={() => setDeleteName(undefined)}>
              Annuler
            </Button>
            <Button
              type="submit"
              form="delete-database-form"
              variant="danger"
              loading={busy}
              disabled={deleteConfirm !== deleteName}
            >
              Confirmer la suppression
            </Button>
          </>
        }
      >
        <form id="delete-database-form" onSubmit={(event) => void remove(event)}>
          {deleteError && (
            <p role="alert" className="mb-3 text-sm">
              {deleteError}
            </p>
          )}
          <Field
            label="Nom de la base"
            htmlFor="delete-db-confirm"
            hint="Saisissez exactement le nom de la base pour confirmer."
            required
          >
            <Input
              id="delete-db-confirm"
              value={deleteConfirm}
              onChange={(event) => setDeleteConfirm(event.target.value)}
            />
          </Field>
        </form>
      </Modal>

      <Modal
        open={importOpen}
        onOpenChange={(open) => {
          setImportOpen(open);
          if (!open) setImportError(undefined);
        }}
        title="Importer une base de données"
        description="Le fichier JSON est envoyé par tranches de 512 Ko."
        footer={
          <>
            <Button variant="secondary" disabled={busy} onClick={() => setImportOpen(false)}>
              Annuler
            </Button>
            <Button type="submit" form="import-database-form" loading={busy} disabled={importDisabled}>
              Importer
            </Button>
          </>
        }
      >
        <form id="import-database-form" onSubmit={(event) => void runImport(event)} className="grid gap-4">
          {importError && (
            <p role="alert" className="text-sm">
              {importError}
            </p>
          )}
          <Field
            label="Base cible"
            htmlFor="import-db-target"
            hint="Nom de la base à créer ou à écraser."
            required
          >
            <Input
              id="import-db-target"
              value={importTarget}
              disabled={busy}
              onChange={(event) => setImportTarget(event.target.value)}
            />
          </Field>
          <Field label="Mode" htmlFor="import-db-mode">
            <select
              id="import-db-mode"
              className={inputClass()}
              value={importMode}
              disabled={busy}
              onChange={(event) => {
                setImportMode(event.target.value as ImportMode);
                setImportConfirm('');
              }}
            >
              <option value="create">Créer une base</option>
              <option value="overwrite">Écraser la base cible</option>
            </select>
          </Field>
          {importMode === 'overwrite' && (
            <Field
              label="Confirmation"
              htmlFor="import-db-confirm"
              hint={`Tapez « ${importTarget.trim()} » pour autoriser l'écrasement.`}
              required
            >
              <Input
                id="import-db-confirm"
                value={importConfirm}
                disabled={busy}
                onChange={(event) => setImportConfirm(event.target.value)}
              />
            </Field>
          )}
          <Field label="Fichier JSON" htmlFor="import-db-file" required>
            <input
              id="import-db-file"
              type="file"
              accept=".json,application/json"
              className={inputClass()}
              disabled={busy}
              onChange={(event) => setImportFile(event.target.files?.[0])}
            />
          </Field>
          {progress !== undefined && (
            <p role="status" className="text-sm">
              Envoi… {progress} %
            </p>
          )}
        </form>
      </Modal>
    </section>
  );
}

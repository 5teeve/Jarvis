import { useEffect, useRef, useState, type FormEvent } from 'react';

import { api } from '../api';
import { useAuth } from '../auth';
import { errorMessage, suggestDomain } from '../helpers';
import type { ProjectType, ProjectView, UpdateProjectInput } from '../types';
import { Button, Field, Input, Modal, inputClass, useToast } from '../ui';
import { DirectoryPickerModal, writeLastProjectDir } from './DirectoryPickerModal';

interface EnvRow {
  id: number;
  key: string;
  value: string;
}

interface ProjectFormProps {
  project: ProjectView;
  onSaved: (project: ProjectView) => void;
  onDeleted: () => void;
}

function sortedEntries(env: Record<string, string>): string {
  return JSON.stringify(Object.entries(env).sort(([left], [right]) => left.localeCompare(right)));
}

export default function ProjectForm({ project, onSaved, onDeleted }: ProjectFormProps) {
  const { info } = useAuth();
  const { toast } = useToast();
  const [name, setName] = useState(project.name);
  const [dir, setDir] = useState(project.dir);
  const [type, setType] = useState<ProjectType>(project.type);
  const [command, setCommand] = useState(project.command);
  const [port, setPort] = useState(String(project.port));
  const [domain, setDomain] = useState(project.domain);
  const nextRowId = useRef(1);
  const [rows, setRows] = useState<EnvRow[]>(() =>
    Object.entries(project.env).map(([key, value]) => ({ id: nextRowId.current++, key, value })),
  );
  const [error, setError] = useState<string | undefined>();
  const [saving, setSaving] = useState(false);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [deleteError, setDeleteError] = useState<string | undefined>();
  const [deleting, setDeleting] = useState(false);
  const [dirPickerOpen, setDirPickerOpen] = useState(false);

  useEffect(() => {
    setName(project.name);
    setDir(project.dir);
    setType(project.type);
    setCommand(project.command);
    setPort(String(project.port));
    setDomain(project.domain);
    setRows(
      Object.entries(project.env).map(([key, value]) => ({ id: nextRowId.current++, key, value })),
    );
    setError(undefined);
  }, [project]);

  const regenerateDomain = () => {
    setDomain(suggestDomain(name.trim() || project.name, info?.domainSuffix ?? ''));
  };

  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setError(undefined);

    const cleanName = name.trim();
    const cleanDir = dir.trim();
    if (!cleanName || !cleanDir) {
      setError('Le nom et le dossier sont obligatoires.');
      return;
    }
    const portNumber = Number(port);
    if (!port || !Number.isInteger(portNumber) || portNumber <= 0) {
      setError('Le port doit être un nombre entier positif.');
      return;
    }

    const env: Record<string, string> = {};
    for (const row of rows) {
      const key = row.key.trim();
      if (!key) continue;
      if (Object.hasOwn(env, key)) {
        setError('Les noms de variables doivent être uniques.');
        return;
      }
      env[key] = row.value;
    }

    const patch: UpdateProjectInput = {};
    if (cleanName !== project.name) patch.name = cleanName;
    if (cleanDir !== project.dir) patch.dir = cleanDir;
    if (type !== project.type) patch.type = type;
    if (command !== project.command) patch.command = command;
    if (portNumber !== project.port) patch.port = portNumber;
    if (sortedEntries(env) !== sortedEntries(project.env)) patch.env = env;
    if (domain.trim() !== project.domain) {
      patch.domain = domain.trim() || suggestDomain(cleanName, info?.domainSuffix ?? '');
    }

    if (Object.keys(patch).length === 0) {
      toast('Aucune modification à enregistrer.');
      return;
    }

    setSaving(true);
    try {
      const updated = await api.update(project.id, patch);
      onSaved(updated);
      toast('Configuration enregistrée.');
    } catch (cause: unknown) {
      const message = errorMessage(cause);
      setError(message);
      toast(message, 'error');
    } finally {
      setSaving(false);
    }
  };

  const remove = async () => {
    setDeleting(true);
    setDeleteError(undefined);
    try {
      await api.remove(project.id);
      setConfirmOpen(false);
      toast(`Projet « ${project.name} » supprimé.`);
      onDeleted();
    } catch (cause: unknown) {
      const message = errorMessage(cause);
      setDeleteError(message);
      toast(message, 'error');
    } finally {
      setDeleting(false);
    }
  };

  return (
    <section aria-labelledby="config-title">
      <h2 id="config-title" className="text-md font-semibold">
        Configuration
      </h2>
      <p className="mt-1 text-sm text-text-muted">
        Arrêtez le projet avant de modifier son dossier, sa commande, ses variables ou son port.
      </p>
      <form onSubmit={(event) => void save(event)} className="mt-4 flex max-w-2xl flex-col gap-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Nom" htmlFor="config-name" error={error} required>
            <Input id="config-name" value={name} onChange={(event) => setName(event.target.value)} />
          </Field>
          <Field label="Type" htmlFor="config-type">
            <select
              id="config-type"
              className={inputClass()}
              value={type}
              onChange={(event) => setType(event.target.value as ProjectType)}
            >
              <option value="php">PHP</option>
              <option value="node">Node.js</option>
              <option value="java">Java</option>
              <option value="other">Autre</option>
            </select>
          </Field>
        </div>
        <Field label="Dossier" htmlFor="config-dir" required>
          <div className="flex gap-2">
            <Input
              id="config-dir"
              value={dir}
              onChange={(event) => setDir(event.target.value)}
              className="font-mono"
            />
            <Button type="button" variant="secondary" onClick={() => setDirPickerOpen(true)}>
              Parcourir…
            </Button>
          </div>
        </Field>
        <Field label="Commande" htmlFor="config-command">
          <Input
            id="config-command"
            value={command}
            onChange={(event) => setCommand(event.target.value)}
            className="font-mono"
          />
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Port" htmlFor="config-port">
            <Input
              id="config-port"
              type="number"
              min={1}
              value={port}
              onChange={(event) => setPort(event.target.value)}
            />
          </Field>
          <Field
            label="Domaine"
            htmlFor="config-domain"
            hint="Vide puis enregistré : régénéré depuis le nom."
          >
            <div className="flex gap-2">
              <Input
                id="config-domain"
                value={domain}
                onChange={(event) => setDomain(event.target.value)}
                className="font-mono"
              />
              <Button
                type="button"
                size="sm"
                variant="secondary"
                aria-label="Régénérer le domaine à partir du nom du projet"
                onClick={regenerateDomain}
              >
                Régénérer
              </Button>
            </div>
          </Field>
        </div>

        <fieldset className="rounded-panel border border-border p-3">
          <legend className="px-1 text-sm font-semibold">Variables d'environnement</legend>
          <p className="mb-2 text-sm text-text-muted">
            PORT et SERVER_PORT sont réservés : ils prennent le port attribué au projet.
          </p>
          <div className="flex flex-col gap-2">
            {rows.map((row, index) => (
              <div key={row.id} className="flex gap-2">
                <Input
                  value={row.key}
                  onChange={(event) =>
                    setRows((current) =>
                      current.map((item) =>
                        item.id === row.id ? { ...item, key: event.target.value } : item,
                      ),
                    )
                  }
                  aria-label={`Nom de la variable ${index + 1}`}
                  placeholder="NOM"
                  className="font-mono"
                />
                <Input
                  value={row.value}
                  onChange={(event) =>
                    setRows((current) =>
                      current.map((item) =>
                        item.id === row.id ? { ...item, value: event.target.value } : item,
                      ),
                    )
                  }
                  aria-label={`Valeur de la variable ${index + 1}`}
                  className="font-mono"
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  aria-label={`Supprimer la variable ${row.key || `n°${index + 1}`}`}
                  onClick={() => setRows((current) => current.filter((item) => item.id !== row.id))}
                >
                  ✕
                </Button>
              </div>
            ))}
          </div>
          <Button
            type="button"
            size="sm"
            variant="secondary"
            className="mt-3"
            onClick={() => setRows((current) => [...current, { id: nextRowId.current++, key: '', value: '' }])}
          >
            Ajouter une variable
          </Button>
        </fieldset>

        <div className="flex flex-wrap items-center gap-3">
          <Button type="submit" loading={saving}>
            Enregistrer
          </Button>
          {error && (
            <p role="alert" className="text-sm">
              {error}
            </p>
          )}
        </div>
      </form>

      <div className="mt-8 flex flex-wrap items-center gap-3 border-t border-border pt-4">
        <Button
          variant="danger"
          onClick={() => {
            setDeleteError(undefined);
            setConfirmOpen(true);
          }}
        >
          Supprimer le projet
        </Button>
        <span className="text-sm text-text-muted">Cette action retire définitivement la fiche du projet.</span>
      </div>

      <Modal
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title="Supprimer le projet ?"
        description={`Le projet « ${project.name} » sera retiré de Jarvis.`}
        footer={
          <>
            <Button variant="secondary" onClick={() => setConfirmOpen(false)}>
              Annuler
            </Button>
            <Button variant="danger" loading={deleting} onClick={() => void remove()}>
              Confirmer la suppression
            </Button>
          </>
        }
      >
        <p className="text-sm">
          Arrêtez le projet avant de le supprimer s'il est en cours d'exécution.
        </p>
        {deleteError && (
          <p role="alert" className="mt-2 text-sm">
            {deleteError}
          </p>
        )}
      </Modal>
      <DirectoryPickerModal
        open={dirPickerOpen}
        onOpenChange={setDirPickerOpen}
        initialPath={dir.trim() || undefined}
        onSelect={(path) => {
          setDir(path);
          writeLastProjectDir(path);
        }}
      />
    </section>
  );
}

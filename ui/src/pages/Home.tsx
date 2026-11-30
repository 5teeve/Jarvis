import { useEffect, useState, type FormEvent } from 'react';

import { api } from '../api';
import { errorMessage } from '../helpers';
import type { CreateProjectInput, ProjectStatus, ProjectType, ProjectView } from '../types';
import { Button, Field, Input, Modal, StatusBadge, inputClass, useToast } from '../ui';
import { useEvents } from '../events';
import { DirectoryPickerModal, writeLastProjectDir } from '../components/DirectoryPickerModal';

type Action = 'start' | 'stop' | 'restart';

const ACTION_LABELS: Record<Action, string> = {
  start: 'Démarrer',
  stop: 'Arrêter',
  restart: 'Redémarrer',
};

function plural(count: number, singular: string, multiple = `${singular}s`): string {
  return `${count} ${count > 1 ? multiple : singular}`;
}

function canRun(action: Action, status: ProjectStatus): boolean {
  switch (action) {
    case 'start':
      return status === 'stopped' || status === 'error';
    case 'stop':
      return status === 'running' || status === 'starting';
    case 'restart':
      return status === 'running' || status === 'error';
  }
}

interface HomeProps {
  onNavigate: (path: string) => void;
}

export default function Home({ onNavigate }: HomeProps) {
  const { statuses } = useEvents();
  const { toast } = useToast();
  const [projects, setProjects] = useState<ProjectView[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | undefined>();
  const [reload, setReload] = useState(0);
  const [busy, setBusy] = useState<Record<string, Action | undefined>>({});
  const [actionErrors, setActionErrors] = useState<Record<string, string>>({});
  const [modalOpen, setModalOpen] = useState(false);
  const [newDir, setNewDir] = useState('');
  const [newName, setNewName] = useState('');
  const [newType, setNewType] = useState<ProjectType | ''>('');
  const [newCommand, setNewCommand] = useState('');
  const [newPort, setNewPort] = useState('');
  const [newDomain, setNewDomain] = useState('');
  const [createError, setCreateError] = useState<string | undefined>();
  const [creating, setCreating] = useState(false);
  const [dirPickerOpen, setDirPickerOpen] = useState(false);

  useEffect(() => {
    let active = true;
    setLoading(true);
    void api
      .list()
      .then((items) => {
        if (!active) return;
        setProjects(items);
        setLoadError(undefined);
      })
      .catch((error: unknown) => {
        if (!active) return;
        setLoadError(errorMessage(error));
        toast(errorMessage(error), 'error');
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [reload, toast]);

  const live = projects.map((project) => ({
    ...project,
    status: statuses[project.id] ?? project.status,
  }));
  const counts: Record<ProjectStatus, number> = {
    stopped: 0,
    starting: 0,
    running: 0,
    error: 0,
  };
  live.forEach((project) => {
    counts[project.status] += 1;
  });

  const runAction = async (project: ProjectView, action: Action) => {
    setBusy((current) => ({ ...current, [project.id]: action }));
    setActionErrors((current) => {
      const next = { ...current };
      delete next[project.id];
      return next;
    });
    try {
      const updated = await api[action](project.id);
      setProjects((current) => current.map((item) => (item.id === updated.id ? updated : item)));
      toast(`${project.name} : ${ACTION_LABELS[action].toLowerCase()} terminé.`);
    } catch (error: unknown) {
      const message = errorMessage(error);
      setActionErrors((current) => ({ ...current, [project.id]: message }));
      toast(message, 'error');
    } finally {
      setBusy((current) => {
        const next = { ...current };
        delete next[project.id];
        return next;
      });
    }
  };

  const resetForm = () => {
    setNewDir('');
    setNewName('');
    setNewType('');
    setNewCommand('');
    setNewPort('');
    setNewDomain('');
    setCreateError(undefined);
  };

  const create = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!newDir.trim()) {
      setCreateError('Le dossier du projet est obligatoire.');
      return;
    }
    const port = newPort.trim() ? Number(newPort) : undefined;
    if (port !== undefined && (!Number.isInteger(port) || port <= 0)) {
      setCreateError('Le port doit être un nombre entier positif.');
      return;
    }

    const input: CreateProjectInput = { dir: newDir.trim() };
    if (newName.trim()) input.name = newName.trim();
    if (newType) input.type = newType;
    if (newCommand.trim()) input.command = newCommand.trim();
    if (port !== undefined) input.port = port;
    if (newDomain.trim()) input.domain = newDomain.trim();

    setCreating(true);
    setCreateError(undefined);
    try {
      const created = await api.create(input);
      setProjects((current) => [...current, created]);
      setModalOpen(false);
      resetForm();
      toast(`Projet « ${created.name} » ajouté.`);
      onNavigate(`/p/${encodeURIComponent(created.id)}`);
    } catch (error: unknown) {
      const message = errorMessage(error);
      setCreateError(message);
      toast(message, 'error');
    } finally {
      setCreating(false);
    }
  };

  return (
    <section aria-labelledby="projects-title">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 id="projects-title" className="text-lg font-semibold">
            Projets
          </h1>
          <p className="text-sm text-text-muted">Gérez vos projets locaux.</p>
        </div>
        <Button onClick={() => setModalOpen(true)}>Ajouter un projet</Button>
      </div>

      <section aria-label="Résumé des statuts" className="mt-6 grid gap-3 sm:grid-cols-4">
        {(['running', 'starting', 'stopped', 'error'] as const).map((status) => (
          <div
            key={status}
            className="flex items-center justify-between gap-2 rounded-panel border border-border bg-bg-surface px-3 py-2"
          >
            <StatusBadge status={status} />
            <span aria-label={plural(counts[status], 'projet')}>{counts[status]}</span>
          </div>
        ))}
      </section>

      {loadError && (
        <div className="mt-6 flex flex-wrap items-center gap-3 rounded-panel border border-border bg-bg-surface p-4">
          <p role="alert" className="text-sm">
            Impossible de charger les projets : {loadError}
          </p>
          <Button size="sm" variant="secondary" onClick={() => setReload((value) => value + 1)}>
            Réessayer
          </Button>
        </div>
      )}

      {loading ? (
        <p className="mt-8 text-text-muted" role="status">
          Chargement des projets…
        </p>
      ) : live.length === 0 ? (
        <div role="status" className="mt-8 rounded-panel border border-border bg-bg-surface p-8 text-center">
          <p className="font-semibold">Aucun projet pour le moment</p>
          <p className="mt-1 text-sm text-text-muted">
            Ajoutez un projet en indiquant son dossier ; le cœur inférera son type et sa commande.
          </p>
          <Button className="mt-4" onClick={() => setModalOpen(true)}>
            Ajouter un projet
          </Button>
        </div>
      ) : (
        <ul className="mt-6 flex flex-col gap-3" aria-label="Liste des projets">
          {live.map((project) => (
            <li
              key={project.id}
              className="flex flex-wrap items-center justify-between gap-4 rounded-panel border border-border bg-bg-surface p-4"
            >
              <div className="min-w-0 flex-1">
                <a href={`#/p/${encodeURIComponent(project.id)}`} className="font-semibold hover:underline">
                  {project.name}
                </a>
                <p className="truncate font-mono text-sm text-text-muted">{project.dir}</p>
                {actionErrors[project.id] && (
                  <p role="alert" className="mt-1 text-sm">
                    {actionErrors[project.id]}
                  </p>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-4 text-sm">
                <StatusBadge status={project.status} />
                {project.domain && (
                  <a
                    href={`https://${project.domain}`}
                    target="_blank"
                    rel="noreferrer"
                    aria-label={`Ouvrir ${project.domain} dans un nouvel onglet`}
                    className="font-mono hover:underline"
                  >
                    {project.domain} ↗
                  </a>
                )}
                <span className="text-text-muted">Port {project.port}</span>
              </div>
              <div role="group" aria-label={`Actions pour ${project.name}`} className="flex gap-2">
                {(['start', 'stop', 'restart'] as const).map((action) => (
                  <Button
                    key={action}
                    size="sm"
                    variant={action === 'stop' ? 'primary' : 'secondary'}
                    aria-label={`${ACTION_LABELS[action]} ${project.name}`}
                    disabled={!canRun(action, project.status) || busy[project.id] !== undefined}
                    loading={busy[project.id] === action}
                    onClick={() => void runAction(project, action)}
                  >
                    {ACTION_LABELS[action]}
                  </Button>
                ))}
              </div>
            </li>
          ))}
        </ul>
      )}

      <Modal
        open={modalOpen}
        onOpenChange={(open) => {
          setModalOpen(open);
          if (!open) resetForm();
        }}
        title="Ajouter un projet"
        description="Seul le dossier est obligatoire : les autres champs peuvent être inférés par le cœur."
        footer={
          <>
            <Button variant="secondary" onClick={() => setModalOpen(false)}>
              Annuler
            </Button>
            <Button type="submit" form="create-project-form" loading={creating} disabled={!newDir.trim()}>
              Ajouter
            </Button>
          </>
        }
      >
        <form id="create-project-form" onSubmit={(event) => void create(event)} className="flex flex-col gap-3">
          <Field label="Dossier" htmlFor="new-dir" error={createError} required>
            <div className="flex gap-2">
              <Input
                id="new-dir"
                value={newDir}
                onChange={(event) => setNewDir(event.target.value)}
                placeholder="/chemin/vers/le/projet"
                className="font-mono"
                autoFocus
              />
              <Button type="button" variant="secondary" onClick={() => setDirPickerOpen(true)}>
                Parcourir…
              </Button>
            </div>
          </Field>
          <Field label="Nom" htmlFor="new-name" hint="Inféré du dossier si le champ est vide.">
            <Input
              id="new-name"
              value={newName}
              onChange={(event) => setNewName(event.target.value)}
            />
          </Field>
          <Field label="Type" htmlFor="new-type">
            <select
              id="new-type"
              className={inputClass()}
              value={newType}
              onChange={(event) => setNewType(event.target.value as ProjectType | '')}
            >
              <option value="">Inféré par le cœur</option>
              <option value="php">PHP</option>
              <option value="node">Node.js</option>
              <option value="java">Java</option>
              <option value="other">Autre</option>
            </select>
          </Field>
          <Field label="Commande" htmlFor="new-command" hint="Inférée du dossier si le champ est vide.">
            <Input
              id="new-command"
              value={newCommand}
              onChange={(event) => setNewCommand(event.target.value)}
              className="font-mono"
            />
          </Field>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label="Port" htmlFor="new-port" hint="Attribué automatiquement si vide.">
              <Input
                id="new-port"
                type="number"
                min={1}
                value={newPort}
                onChange={(event) => setNewPort(event.target.value)}
              />
            </Field>
            <Field label="Domaine" htmlFor="new-domain" hint="Généré automatiquement si vide.">
              <Input
                id="new-domain"
                value={newDomain}
                onChange={(event) => setNewDomain(event.target.value)}
                className="font-mono"
              />
            </Field>
          </div>
        </form>
      </Modal>
      <DirectoryPickerModal
        open={dirPickerOpen}
        onOpenChange={setDirPickerOpen}
        initialPath={newDir.trim() || undefined}
        onSelect={(path) => {
          setNewDir(path);
          writeLastProjectDir(path);
        }}
      />
    </section>
  );
}

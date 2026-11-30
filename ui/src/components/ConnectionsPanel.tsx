import { useCallback, useEffect, useState, type FormEvent } from 'react';

import { api } from '../api';
import { dbApi } from '../dbApi';
import { errorMessage } from '../helpers';
import type {
  DatabaseConnection,
  DatabaseConnectionInput,
  DatabaseEngine,
  ProjectView,
} from '../types';
import { Button, Field, Input, Modal, inputClass, useToast } from '../ui';

interface FormState {
  name: string;
  engine: DatabaseEngine;
  host: string;
  port: string;
  user: string;
  password: string;
  database: string;
  path: string;
}

const ENGINE_LABELS: Record<DatabaseEngine, string> = {
  sqlite: 'SQLite',
  mysql: 'MySQL',
  postgres: 'PostgreSQL',
};

const DEFAULT_PORTS: Record<DatabaseEngine, string> = {
  sqlite: '',
  mysql: '3306',
  postgres: '5432',
};

function emptyForm(): FormState {
  return {
    name: '',
    engine: 'sqlite',
    host: '',
    port: DEFAULT_PORTS.sqlite,
    user: '',
    password: '',
    database: '',
    path: '',
  };
}

function formFromConnection(connection: DatabaseConnection): FormState {
  return {
    name: connection.name,
    engine: connection.engine,
    host: connection.host,
    port: connection.port ? String(connection.port) : DEFAULT_PORTS[connection.engine],
    user: connection.user,
    password: '',
    database: connection.database,
    path: connection.path,
  };
}

export default function ConnectionsPanel() {
  const { toast } = useToast();
  const [connections, setConnections] = useState<DatabaseConnection[]>([]);
  const [projects, setProjects] = useState<ProjectView[]>([]);
  const [linkedProjects, setLinkedProjects] = useState<Record<string, string[]>>({});
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | undefined>();
  const [formOpen, setFormOpen] = useState(false);
  const [editing, setEditing] = useState<DatabaseConnection | undefined>();
  const [form, setForm] = useState<FormState>(emptyForm);
  const [formError, setFormError] = useState<string | undefined>();
  const [saving, setSaving] = useState(false);
  const [showPassword, setShowPassword] = useState(false);
  const [testingId, setTestingId] = useState<string | undefined>();
  const [toDelete, setToDelete] = useState<DatabaseConnection | undefined>();
  const [deleting, setDeleting] = useState(false);
  const [deleteError, setDeleteError] = useState<string | undefined>();
  const [busyLink, setBusyLink] = useState<string | undefined>();

  const load = useCallback(async () => {
    const [allConnections, allProjects] = await Promise.all([dbApi.list(), api.list()]);
    const associations = await Promise.all(
      allProjects.map(async (project) => ({
        projectId: project.id,
        connections: await dbApi.list(project.id),
      })),
    );
    const linked: Record<string, string[]> = {};
    for (const association of associations) {
      for (const connection of association.connections) {
        const current = linked[connection.id] ?? [];
        linked[connection.id] = [...current, association.projectId];
      }
    }
    setConnections(allConnections);
    setProjects(allProjects);
    setLinkedProjects(linked);
  }, []);

  useEffect(() => {
    let active = true;
    setLoading(true);
    void load()
      .then(() => {
        if (active) setLoadError(undefined);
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
  }, [load, toast]);

  const refresh = () => {
    void load().catch((cause: unknown) => toast(errorMessage(cause), 'error'));
  };

  const openCreate = () => {
    setEditing(undefined);
    setForm(emptyForm());
    setFormError(undefined);
    setShowPassword(false);
    setFormOpen(true);
  };

  const openEdit = (connection: DatabaseConnection) => {
    setEditing(connection);
    setForm(formFromConnection(connection));
    setFormError(undefined);
    setShowPassword(false);
    setFormOpen(true);
  };

  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setFormError(undefined);

    const name = form.name.trim();
    if (!name) {
      setFormError('Le nom de la connexion est requis.');
      return;
    }
    const portText = form.port.trim();
    const port = portText ? Number(portText) : 0;
    if (form.engine !== 'sqlite' && (!Number.isInteger(port) || port < 1 || port > 65535)) {
      setFormError('Le port doit être compris entre 1 et 65535.');
      return;
    }
    if (form.engine !== 'sqlite' && !form.host.trim()) {
      setFormError("L'hôte de la base de données est requis.");
      return;
    }
    if (form.engine === 'sqlite' && !form.path.trim()) {
      setFormError('Le dossier SQLite est requis.');
      return;
    }

    // Sur une édition, le mot de passe reste vide : le cœur conserve le secret
    // enregistré et aucun mot de passe n'est renvoyé par l'API.
    const input: DatabaseConnectionInput = {
      name,
      engine: form.engine,
      host: form.host.trim(),
      port,
      user: form.user.trim(),
      password: form.password,
      database: form.database.trim(),
      path: form.path.trim(),
    };

    setSaving(true);
    try {
      if (editing) {
        await dbApi.update(editing.id, input);
        toast('Connexion mise à jour.');
      } else {
        await dbApi.create(input);
        toast('Connexion créée.');
      }
      setFormOpen(false);
      refresh();
    } catch (cause: unknown) {
      const message = errorMessage(cause);
      setFormError(message);
      toast(message, 'error');
    } finally {
      setSaving(false);
    }
  };

  const testConnection = async (connection: DatabaseConnection) => {
    setTestingId(connection.id);
    try {
      await dbApi.test(connection.id);
      toast('Connexion OK');
    } catch {
      toast('Connexion impossible', 'error');
    } finally {
      setTestingId(undefined);
    }
  };

  const remove = async () => {
    if (!toDelete) return;
    setDeleting(true);
    setDeleteError(undefined);
    try {
      await dbApi.remove(toDelete.id);
      setToDelete(undefined);
      toast('Connexion supprimée.');
      refresh();
    } catch (cause: unknown) {
      const message = errorMessage(cause);
      setDeleteError(message);
      toast(message, 'error');
    } finally {
      setDeleting(false);
    }
  };

  const toggleLink = async (connection: DatabaseConnection, project: ProjectView, linked: boolean) => {
    const key = `${connection.id}:${project.id}`;
    setBusyLink(key);
    try {
      if (linked) {
        await dbApi.unlink(connection.id, project.id);
      } else {
        await dbApi.link(connection.id, project.id);
      }
      setLinkedProjects((current) => {
        const ids = current[connection.id] ?? [];
        return {
          ...current,
          [connection.id]: linked
            ? ids.filter((id) => id !== project.id)
            : [...ids, project.id],
        };
      });
      toast(linked ? 'Association retirée.' : 'Projet associé à la connexion.');
    } catch (cause: unknown) {
      toast(errorMessage(cause), 'error');
    } finally {
      setBusyLink(undefined);
    }
  };

  return (
    <section aria-labelledby="connections-title" className="rounded-panel border border-border bg-bg-surface p-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="connections-title" className="text-md font-semibold">
          Bases de données
        </h2>
        <Button size="sm" variant="secondary" onClick={openCreate}>
          Ajouter une connexion
        </Button>
      </div>
      <p className="mt-1 text-sm text-text-muted">
        Déclarez une connexion une seule fois et associez-la aux projets qui l'utilisent.
      </p>

      {loadError && (
        <p role="alert" className="mt-3 text-sm">
          {loadError}
        </p>
      )}
      {loading ? (
        <p className="mt-3 text-sm text-text-muted">Chargement des connexions…</p>
      ) : connections.length === 0 ? (
        <p className="mt-3 text-sm text-text-muted">Aucune connexion déclarée.</p>
      ) : (
        <ul className="mt-4 flex flex-col gap-3">
          {connections.map((connection) => (
            <li key={connection.id} className="rounded-panel border border-border bg-bg-base p-3">
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div>
                  <h3 className="font-semibold">{connection.name}</h3>
                  <p className="mt-1 text-sm text-text-muted">
                    {ENGINE_LABELS[connection.engine]} ·{' '}
                    {connection.engine === 'sqlite'
                      ? connection.path || '—'
                      : `${connection.host}${connection.port ? `:${connection.port}` : ''}`}
                    {connection.database ? ` · Base par défaut : ${connection.database}` : ''}
                  </p>
                  {connection.hasPassword && (
                    <p className="mt-1 text-sm text-text-muted">Mot de passe enregistré</p>
                  )}
                </div>
                <div className="flex flex-wrap gap-2">
                  <Button size="sm" variant="secondary" onClick={() => openEdit(connection)}>
                    Modifier
                  </Button>
                  <Button
                    size="sm"
                    variant="secondary"
                    loading={testingId === connection.id}
                    onClick={() => void testConnection(connection)}
                  >
                    Tester
                  </Button>
                  <Button
                    size="sm"
                    variant="danger"
                    onClick={() => {
                      setDeleteError(undefined);
                      setToDelete(connection);
                    }}
                  >
                    Supprimer
                  </Button>
                </div>
              </div>

              <fieldset className="mt-3 rounded-panel border border-border p-3">
                <legend className="px-1 text-sm font-semibold">Projets associés</legend>
                {projects.length === 0 ? (
                  <p className="text-sm text-text-muted">Aucun projet déclaré.</p>
                ) : (
                  <div className="flex flex-wrap gap-x-4 gap-y-2">
                    {projects.map((project) => {
                      const ids = linkedProjects[connection.id] ?? [];
                      const linked = ids.includes(project.id);
                      return (
                        <label key={project.id} className="flex items-center gap-2 text-sm">
                          <input
                            type="checkbox"
                            checked={linked}
                            disabled={busyLink === `${connection.id}:${project.id}`}
                            onChange={() => void toggleLink(connection, project, linked)}
                          />
                          {project.name}
                        </label>
                      );
                    })}
                  </div>
                )}
              </fieldset>
            </li>
          ))}
        </ul>
      )}

      <Modal
        open={formOpen}
        onOpenChange={(open) => {
          setFormOpen(open);
          if (!open) setFormError(undefined);
        }}
        title={editing ? 'Modifier la connexion' : 'Ajouter une connexion'}
        description="Le mot de passe n'est jamais affiché après enregistrement."
        footer={
          <>
            <Button variant="secondary" onClick={() => setFormOpen(false)}>
              Annuler
            </Button>
            <Button type="submit" form="connection-form" loading={saving}>
              {editing ? 'Enregistrer' : 'Créer'}
            </Button>
          </>
        }
      >
        <form id="connection-form" onSubmit={(event) => void save(event)} className="grid gap-4 sm:grid-cols-2">
          {formError && (
            <p role="alert" className="text-sm sm:col-span-2">
              {formError}
            </p>
          )}
          <Field label="Nom" htmlFor="conn-name" required>
            <Input
              id="conn-name"
              value={form.name}
              onChange={(event) => setForm((current) => ({ ...current, name: event.target.value }))}
            />
          </Field>
          <Field label="Moteur" htmlFor="conn-engine">
            <select
              id="conn-engine"
              className={inputClass()}
              value={form.engine}
              onChange={(event) => {
                const engine = event.target.value as DatabaseEngine;
                setForm((current) => ({ ...current, engine, port: DEFAULT_PORTS[engine] }));
              }}
            >
              <option value="sqlite">SQLite</option>
              <option value="mysql">MySQL</option>
              <option value="postgres">PostgreSQL</option>
            </select>
          </Field>
          <Field label="Hôte" htmlFor="conn-host" required={form.engine !== 'sqlite'}>
            <Input
              id="conn-host"
              value={form.host}
              onChange={(event) => setForm((current) => ({ ...current, host: event.target.value }))}
              className="font-mono"
            />
          </Field>
          <Field label="Port" htmlFor="conn-port" required={form.engine !== 'sqlite'}>
            <Input
              id="conn-port"
              type="number"
              min={1}
              max={65535}
              value={form.port}
              onChange={(event) => setForm((current) => ({ ...current, port: event.target.value }))}
            />
          </Field>
          <Field label="Utilisateur" htmlFor="conn-user">
            <Input
              id="conn-user"
              value={form.user}
              onChange={(event) => setForm((current) => ({ ...current, user: event.target.value }))}
            />
          </Field>
          <Field
            label="Mot de passe"
            htmlFor="conn-password"
            hint={editing ? 'Laissez vide pour conserver le mot de passe enregistré.' : undefined}
          >
            <div className="flex gap-2">
              <Input
                id="conn-password"
                type={showPassword ? 'text' : 'password'}
                value={form.password}
                onChange={(event) =>
                  setForm((current) => ({ ...current, password: event.target.value }))
                }
                autoComplete="new-password"
              />
              <Button
                type="button"
                size="sm"
                variant="secondary"
                onClick={() => setShowPassword((current) => !current)}
              >
                {showPassword ? 'Masquer' : 'Afficher'}
              </Button>
            </div>
          </Field>
          <Field label="Base par défaut" htmlFor="conn-database">
            <Input
              id="conn-database"
              value={form.database}
              onChange={(event) =>
                setForm((current) => ({ ...current, database: event.target.value }))
              }
            />
          </Field>
          {form.engine === 'sqlite' && (
            <Field
              label="Dossier SQLite"
              htmlFor="conn-path"
              hint="Dossier existant contenant les fichiers .db."
              required
            >
              <Input
                id="conn-path"
                value={form.path}
                onChange={(event) => setForm((current) => ({ ...current, path: event.target.value }))}
                className="font-mono"
              />
            </Field>
          )}
        </form>
      </Modal>

      <Modal
        open={toDelete !== undefined}
        onOpenChange={(open) => {
          if (!open) setToDelete(undefined);
        }}
        title="Supprimer la connexion ?"
        description={`La connexion « ${toDelete?.name ?? ''} » sera retirée de Jarvis.`}
        footer={
          <>
            <Button variant="secondary" onClick={() => setToDelete(undefined)}>
              Annuler
            </Button>
            <Button variant="danger" loading={deleting} onClick={() => void remove()}>
              Confirmer la suppression
            </Button>
          </>
        }
      >
        <p className="text-sm">
          Ses associations avec les projets seront retirées. Les bases de données ne sont pas
          supprimées.
        </p>
        {deleteError && (
          <p role="alert" className="mt-2 text-sm">
            {deleteError}
          </p>
        )}
      </Modal>
    </section>
  );
}

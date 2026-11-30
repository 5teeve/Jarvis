import { useEffect, useMemo, useState } from 'react';

import { api } from '../api';
import DatabasesPanel from '../components/DatabasesPanel';
import LogViewer from '../components/LogViewer';
import ProjectForm from '../components/ProjectForm';
import TerminalPane from '../components/TerminalPane';
import { useEvents } from '../events';
import { errorMessage } from '../helpers';
import type { ProjectStatus, ProjectView } from '../types';
import { Button, StatusBadge, Tabs, TabsContent, TabsList, TabsTrigger, useToast } from '../ui';

type Action = 'start' | 'stop' | 'restart';
type Tab = 'logs' | 'terminal' | 'config' | 'databases';

const ACTION_LABELS: Record<Action, string> = {
  start: 'Démarrer',
  stop: 'Arrêter',
  restart: 'Redémarrer',
};

const VALID_TABS = new Set<Tab>(['logs', 'terminal', 'config', 'databases']);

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

interface ProjectPageProps {
  projectId: string;
  tab?: string;
  onNavigate: (path: string) => void;
  onTabChange: (tab: Tab) => void;
}

export default function ProjectPage({ projectId, tab, onNavigate, onTabChange }: ProjectPageProps) {
  const { statuses } = useEvents();
  const { toast } = useToast();
  const [project, setProject] = useState<ProjectView | undefined>();
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | undefined>();
  const [busy, setBusy] = useState<Action | undefined>();
  const [actionError, setActionError] = useState<string | undefined>();

  useEffect(() => {
    let active = true;
    setLoading(true);
    setError(undefined);
    void api
      .get(projectId)
      .then((value) => {
        if (!active) return;
        setProject(value);
      })
      .catch((cause: unknown) => {
        if (!active) return;
        setError(errorMessage(cause));
        toast(errorMessage(cause), 'error');
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [projectId, toast]);

  const status = project ? statuses[project.id] ?? project.status : undefined;
  const activeTab = useMemo<Tab>(() => (tab && VALID_TABS.has(tab as Tab) ? (tab as Tab) : 'logs'), [tab]);

  const runAction = async (action: Action) => {
    if (!project) return;
    setBusy(action);
    setActionError(undefined);
    try {
      const updated = await api[action](project.id);
      setProject(updated);
      toast(`${project.name} : ${ACTION_LABELS[action].toLowerCase()} terminé.`);
    } catch (cause: unknown) {
      const message = errorMessage(cause);
      setActionError(message);
      toast(message, 'error');
    } finally {
      setBusy(undefined);
    }
  };

  if (loading) {
    return (
      <p role="status" className="text-text-muted">
        Chargement du projet…
      </p>
    );
  }
  if (error || !project || !status) {
    return (
      <section aria-labelledby="project-error-title">
        <h1 id="project-error-title" className="text-lg font-semibold">
          Projet introuvable
        </h1>
        <p role="alert" className="mt-2 text-sm">
          {error ?? "Ce projet n'existe pas ou n'est plus accessible."}
        </p>
        <Button className="mt-4" variant="secondary" onClick={() => onNavigate('/')}>
          Retour à l'accueil
        </Button>
      </section>
    );
  }

  return (
    <section aria-labelledby="project-title">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-3">
            <h1 id="project-title" className="text-lg font-semibold">
              {project.name}
            </h1>
            <StatusBadge status={status} />
          </div>
          <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-text-muted">
            {project.domain && (
              <a
                href={`https://${project.domain}`}
                target="_blank"
                rel="noreferrer"
                className="font-mono hover:underline"
              >
                {project.domain} ↗
              </a>
            )}
            <span>Port {project.port}</span>
            <span className="truncate font-mono">{project.dir}</span>
          </div>
          {actionError && (
            <p role="alert" className="mt-2 text-sm">
              {actionError}
            </p>
          )}
        </div>
        <div role="group" aria-label={`Actions pour ${project.name}`} className="flex flex-wrap gap-2">
          {(['start', 'stop', 'restart'] as const).map((action) => (
            <Button
              key={action}
              size="sm"
              variant={action === 'stop' ? 'primary' : 'secondary'}
              aria-label={`${ACTION_LABELS[action]} ${project.name}`}
              disabled={!canRun(action, status) || busy !== undefined}
              loading={busy === action}
              onClick={() => void runAction(action)}
            >
              {ACTION_LABELS[action]}
            </Button>
          ))}
        </div>
      </div>

      <Tabs
        value={activeTab}
        onValueChange={(value) => onTabChange(value as Tab)}
        className="mt-6"
      >
        <TabsList aria-label="Sections du projet">
          <TabsTrigger value="logs">Journaux</TabsTrigger>
          <TabsTrigger value="terminal">Terminal</TabsTrigger>
          <TabsTrigger value="databases">Bases de données</TabsTrigger>
          <TabsTrigger value="config">Configuration</TabsTrigger>
        </TabsList>
        <TabsContent value="logs">
          <LogViewer projectId={project.id} />
        </TabsContent>
        <TabsContent value="terminal" forceMount className="data-[state=inactive]:hidden">
          <TerminalPane projectId={project.id} active={activeTab === 'terminal'} />
        </TabsContent>
        <TabsContent value="databases">
          <DatabasesPanel projectId={project.id} />
        </TabsContent>
        <TabsContent value="config">
          <ProjectForm
            project={project}
            onSaved={(updated) => setProject(updated)}
            onDeleted={() => onNavigate('/')}
          />
        </TabsContent>
      </Tabs>
    </section>
  );
}

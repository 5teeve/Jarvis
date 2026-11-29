import { useState, type FormEvent } from 'react';

import { useAuth } from './auth';
import { useEvents } from './events';
import { Button, Field, Input, StatusBadge } from './ui';
import type { ProjectStatus } from './types';

const CONNECTION_LABELS = {
  offline: '○ Déconnecté',
  connecting: '◐ Connexion',
  open: '● Temps réel actif',
  reconnecting: '◐ Reconnexion',
} as const;

function Login() {
  const { signIn } = useAuth();
  const [token, setToken] = useState('');
  const [error, setError] = useState<string | undefined>();
  const [busy, setBusy] = useState(false);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    const ok = await signIn(token);
    setBusy(false);
    if (!ok) setError("Jeton invalide. Vérifiez la commande « jarvis --print-token ».");
  };

  return (
    <main className="mx-auto flex min-h-screen max-w-md items-center px-4">
      <form
        onSubmit={(event) => void submit(event)}
        className="w-full rounded-panel border border-border bg-bg-surface p-6"
      >
        <h1 className="text-lg font-semibold">Connexion à Jarvis</h1>
        <p className="mt-1 text-sm text-text-muted">
          Saisissez le jeton affiché par la commande suivante :
        </p>
        <code className="mt-3 block rounded-control border border-border bg-bg-base px-2 py-1 font-mono text-sm">
          jarvis --print-token
        </code>
        <div className="mt-5">
          <Field label="Jeton d'API" htmlFor="token" error={error} required>
            <Input
              id="token"
              type="password"
              autoComplete="current-password"
              value={token}
              onChange={(event) => setToken(event.target.value)}
              invalid={Boolean(error)}
              aria-describedby={error ? 'token-error' : undefined}
              required
            />
          </Field>
        </div>
        <Button type="submit" className="mt-5 w-full" loading={busy} disabled={!token.trim()}>
          Se connecter
        </Button>
      </form>
    </main>
  );
}

export default function App() {
  const { status, info, signOut } = useAuth();
  const { connection, statuses } = useEvents();

  if (status === 'loading') {
    return <main className="p-6 text-text-muted">Chargement…</main>;
  }
  if (status !== 'authenticated') return <Login />;

  // Task 5 replaces this placeholder with the projects, detail and settings screens.
  const liveStatuses = Object.values(statuses) as ProjectStatus[];

  return (
    <div className="min-h-screen">
      <header className="flex items-center justify-between gap-4 border-b border-border bg-bg-surface px-4 py-3">
        <div className="flex items-baseline gap-3">
          <span className="text-lg font-semibold">Jarvis</span>
          {info && <span className="text-sm text-text-muted">v{info.version}</span>}
        </div>
        <Button variant="ghost" size="sm" onClick={signOut}>
          Déconnexion
        </Button>
      </header>
      <main className="mx-auto max-w-4xl px-4 py-8">
        <h1 className="text-lg font-semibold">Projets</h1>
        <p className="mt-2 text-text-muted">
          La liste des projets sera affichée ici. Les événements du cœur sont déjà actifs.
        </p>
        <div className="mt-6 flex flex-wrap items-center gap-6 rounded-panel border border-border bg-bg-surface p-4 text-sm">
          <span>{CONNECTION_LABELS[connection]}</span>
          <span aria-label="Projets suivis en direct">
            {liveStatuses.length} projet{liveStatuses.length > 1 ? 's' : ''} suivi
            {liveStatuses.length > 1 ? 's' : ''}
          </span>
          {liveStatuses.length > 0 && <StatusBadge status={liveStatuses[0] ?? 'stopped'} />}
        </div>
      </main>
    </div>
  );
}

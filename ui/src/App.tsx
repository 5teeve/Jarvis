import { useEffect, useState } from 'react';

import { useAuth } from './auth';
import { useEvents } from './events';
import Home from './pages/Home';
import Login from './pages/Login';
import ProjectPage from './pages/Project';
import Settings from './pages/Settings';
import { Button } from './ui';

type Route =
  | { name: 'home' }
  | { name: 'project'; id: string; tab?: string }
  | { name: 'settings' };

const CONNECTION_LABELS = {
  offline: '○ Déconnecté',
  connecting: '◐ Connexion',
  open: '● Temps réel actif',
  reconnecting: '◐ Reconnexion',
} as const;

function parseRoute(hash: string): Route {
  const value = hash.startsWith('#') ? hash.slice(1) : hash;
  const path = value.split('?')[0] ?? '/';
  if (path === '/settings') return { name: 'settings' };
  const projectMatch = /^\/p\/([^/]+)(?:\/([^/]+))?$/.exec(path);
  if (projectMatch?.[1]) {
    try {
      return {
        name: 'project',
        id: decodeURIComponent(projectMatch[1]),
        tab: projectMatch[2] ? decodeURIComponent(projectMatch[2]) : undefined,
      };
    } catch {
      return { name: 'home' };
    }
  }
  return { name: 'home' };
}

function useHashRoute(): Route {
  const [route, setRoute] = useState<Route>(() => parseRoute(window.location.hash));
  useEffect(() => {
    const update = () => setRoute(parseRoute(window.location.hash));
    window.addEventListener('hashchange', update);
    return () => window.removeEventListener('hashchange', update);
  }, []);
  return route;
}

function navigate(path: string): void {
  window.location.hash = path;
}

export default function App() {
  const { status, info, signOut } = useAuth();
  const { connection } = useEvents();
  const route = useHashRoute();

  if (status === 'loading') {
    return <main className="p-6 text-text-muted">Chargement…</main>;
  }
  if (status !== 'authenticated') return <Login />;

  return (
    <div className="min-h-screen">
      <button
        type="button"
        className="sr-only focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:z-50 focus:rounded-control focus:border focus:border-border focus:bg-bg-base focus:px-3 focus:py-2"
        onClick={() => {
          const main = document.getElementById('main-content');
          if (main instanceof HTMLElement) {
            main.focus();
          }
        }}
      >
        Aller au contenu
      </button>
      <header className="flex flex-wrap items-center justify-between gap-4 border-b border-border bg-bg-surface px-4 py-3">
        <div className="flex flex-wrap items-center gap-4">
          <a href="#/" className="flex items-baseline gap-2 hover:underline">
            <span className="text-lg font-semibold">Jarvis</span>
            {info && <span className="text-sm text-text-muted">v{info.version}</span>}
          </a>
          <nav aria-label="Navigation principale" className="flex items-center gap-3 text-sm">
            <a
              href="#/"
              className={route.name === 'home' ? 'font-semibold' : 'text-text-muted hover:text-text-primary'}
              aria-current={route.name === 'home' ? 'page' : undefined}
            >
              Projets
            </a>
            <a
              href="#/settings"
              className={
                route.name === 'settings' ? 'font-semibold' : 'text-text-muted hover:text-text-primary'
              }
              aria-current={route.name === 'settings' ? 'page' : undefined}
            >
              Réglages
            </a>
          </nav>
        </div>
        <div className="flex items-center gap-3 text-sm">
          <span aria-label="État de la connexion temps réel">{CONNECTION_LABELS[connection]}</span>
          <Button variant="ghost" size="sm" onClick={signOut}>
            Déconnexion
          </Button>
        </div>
      </header>
      <main id="main-content" tabIndex={-1} className="mx-auto max-w-5xl px-4 py-8">
        {route.name === 'home' && <Home onNavigate={navigate} />}
        {route.name === 'settings' && <Settings onNavigate={navigate} />}
        {route.name === 'project' && (
          <ProjectPage
            projectId={route.id}
            tab={route.tab}
            onNavigate={navigate}
            onTabChange={(tab) => navigate(`/p/${encodeURIComponent(route.id)}/${tab}`)}
          />
        )}
      </main>
    </div>
  );
}

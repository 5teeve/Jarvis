import { useAuth } from '../auth';
import { api } from '../api';
import { errorMessage } from '../helpers';
import { Button, StatusBadge, useToast } from '../ui';
import ConnectionsPanel from '../components/ConnectionsPanel';

interface SettingsProps {
  onNavigate: (path: string) => void;
}

export default function Settings({ onNavigate }: SettingsProps) {
  const { info, refreshInfo, signOut } = useAuth();
  const { toast } = useToast();

  const downloadCA = async () => {
    try {
      const pem = await api.rootCA();
      const blob = new Blob([pem], { type: 'application/x-pem-file' });
      const url = URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = url;
      link.download = 'jarvis-local-ca.crt';
      link.click();
      setTimeout(() => URL.revokeObjectURL(url), 0);
    } catch (cause: unknown) {
      toast(errorMessage(cause), 'error');
    }
  };

  const proxyStatus = info?.proxy.ok ? 'running' : info?.proxy.enabled ? 'error' : 'stopped';
  const proxyLabel = info?.proxy.ok
    ? 'Actif'
    : info?.proxy.enabled
      ? 'En erreur'
      : 'Désactivé';

  return (
    <section aria-labelledby="settings-title" className="max-w-3xl">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h1 id="settings-title" className="text-lg font-semibold">
          Réglages
        </h1>
        <Button size="sm" variant="secondary" onClick={() => void refreshInfo().catch((e) => toast(errorMessage(e), 'error'))}>
          Actualiser
        </Button>
      </div>
      <p className="mt-1 text-sm text-text-muted">Informations du cœur Jarvis en cours d'exécution.</p>

      <div className="mt-6 grid gap-4">
        <section className="rounded-panel border border-border bg-bg-surface p-4">
          <h2 className="text-md font-semibold">Cœur</h2>
          <dl className="mt-3 grid gap-2 text-sm sm:grid-cols-[12rem_1fr]">
            <dt className="text-text-muted">Version</dt>
            <dd className="font-mono">{info?.version ?? '—'}</dd>
            <dt className="text-text-muted">Écoute API</dt>
            <dd className="font-mono">{info?.listen ?? '—'}</dd>
            <dt className="text-text-muted">Dossier de données</dt>
            <dd className="font-mono break-all">{info?.dataDir ?? '—'}</dd>
            <dt className="text-text-muted">Suffixe de domaine</dt>
            <dd className="font-mono">{info?.domainSuffix ? `.${info.domainSuffix}` : '—'}</dd>
          </dl>
        </section>

        <ConnectionsPanel />

        <section className="rounded-panel border border-border bg-bg-surface p-4">
          <h2 className="text-md font-semibold">Proxy local</h2>
          <dl className="mt-3 grid gap-2 text-sm sm:grid-cols-[12rem_1fr]">
            <dt className="text-text-muted">État</dt>
            <dd className="flex flex-wrap items-center gap-2">
              <StatusBadge status={proxyStatus} />
              <span>{proxyLabel}</span>
              {info?.proxy.error && <span className="text-text-muted">({info.proxy.error})</span>}
            </dd>
            <dt className="text-text-muted">Port HTTP</dt>
            <dd className="font-mono">{info?.proxy.httpPort ?? info?.httpPort ?? '—'}</dd>
            <dt className="text-text-muted">Port HTTPS</dt>
            <dd className="font-mono">{info?.proxy.httpsPort ?? info?.httpsPort ?? '—'}</dd>
            <dt className="text-text-muted">Configuration DNS</dt>
            <dd className="font-mono break-all">{info?.dnsConfigPath ?? '—'}</dd>
          </dl>
          <div className="mt-4 flex flex-wrap gap-2">
            <Button size="sm" variant="secondary" onClick={() => void downloadCA()}>
              Télécharger l'autorité locale (CA)
            </Button>
          </div>
        </section>

        <section className="rounded-panel border border-border bg-bg-surface p-4">
          <h2 className="text-md font-semibold">Commandes utiles</h2>
          <ul className="mt-3 flex flex-col gap-2 text-sm">
            <li>
              <span className="text-text-muted">Afficher le jeton : </span>
              <code className="rounded-control border border-border bg-bg-base px-1.5 py-0.5 font-mono">
                jarvis --print-token
              </code>
            </li>
            <li>
              <span className="text-text-muted">Version : </span>
              <code className="rounded-control border border-border bg-bg-base px-1.5 py-0.5 font-mono">
                jarvis --version
              </code>
            </li>
          </ul>
        </section>

        <section className="rounded-panel border border-border bg-bg-surface p-4">
          <h2 className="text-md font-semibold">Session</h2>
          <p className="mt-2 text-sm text-text-muted">
            La déconnexion efface le jeton mémorisé dans cette interface.
          </p>
          <div className="mt-4 flex flex-wrap gap-2">
            <Button variant="secondary" onClick={signOut}>
              Se déconnecter
            </Button>
            <Button variant="ghost" onClick={() => onNavigate('/')}>
              Retour à l'accueil
            </Button>
          </div>
        </section>
      </div>
    </section>
  );
}

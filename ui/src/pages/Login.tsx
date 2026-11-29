import { useState, type FormEvent } from 'react';

import { useAuth } from '../auth';
import { Button, Field, Input } from '../ui';

export default function Login() {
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

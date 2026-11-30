import type {
  ApiErrorBody,
  CoreInfo,
  CreateProjectInput,
  DirectoryListing,
  Health,
  LogLine,
  ProjectView,
  UpdateProjectInput,
} from './types';

const SESSION_KEY = 'jarvis.token';
const UNAUTHORIZED_EVENT = 'jarvis:unauthorized';

function storedToken(): string | undefined {
  try {
    return sessionStorage.getItem(SESSION_KEY) ?? undefined;
  } catch {
    return undefined;
  }
}

// A token injected by Tauri stays in memory; a browser login uses sessionStorage.
const injectedToken = window.__JARVIS_TOKEN__?.trim() || undefined;
let token: string | undefined = injectedToken ?? storedToken();

export function getToken(): string | undefined {
  return token || undefined;
}

export function setToken(value: string): void {
  token = value.trim() || undefined;
  if (!token) {
    clearToken();
    return;
  }
  try {
    sessionStorage.setItem(SESSION_KEY, token);
  } catch {
    // Session storage can be unavailable; the in-memory token still works.
  }
}

export function clearToken(): void {
  token = undefined;
  try {
    sessionStorage.removeItem(SESSION_KEY);
  } catch {
    // Nothing to clear when storage is unavailable.
  }
}

export function onUnauthorized(listener: () => void): () => void {
  window.addEventListener(UNAUTHORIZED_EVENT, listener);
  return () => window.removeEventListener(UNAUTHORIZED_EVENT, listener);
}

function unauthorized(): void {
  clearToken();
  window.dispatchEvent(new Event(UNAUTHORIZED_EVENT));
}

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
    this.code = code;
  }
}

export async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = new Headers(init.headers);
  const current = getToken();
  if (current) headers.set('Authorization', `Bearer ${current}`);
  if (typeof init.body === 'string') headers.set('Content-Type', 'application/json');

  let response: Response;
  try {
    response = await fetch(`/api${path}`, { ...init, headers });
  } catch (cause) {
    throw new ApiError(
      0,
      'network',
      cause instanceof Error ? `Connexion impossible : ${cause.message}` : 'Connexion impossible.',
    );
  }

  if (response.status === 401) {
    unauthorized();
    throw new ApiError(401, 'unauthorized', "Jeton d'API manquant ou invalide.");
  }
  if (!response.ok) {
    let body: Partial<ApiErrorBody> = {};
    try {
      body = (await response.json()) as Partial<ApiErrorBody>;
    } catch {
      // The core normally returns JSON; keep a usable message otherwise.
    }
    throw new ApiError(
      response.status,
      body.code ?? 'request_failed',
      body.message ?? `Requête échouée (${response.status}).`,
    );
  }
  if (response.status === 204) return undefined as T;
  if (!response.headers.get('content-type')?.includes('application/json')) {
    return (await response.text()) as T;
  }
  return (await response.json()) as T;
}

function websocketURL(pathname: string, params: URLSearchParams): string {
  const url = new URL(pathname, window.location.origin);
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  url.search = params.toString();
  return url.toString();
}

function authParams(): URLSearchParams {
  const params = new URLSearchParams();
  const current = getToken();
  if (current) params.set('token', current);
  return params;
}

/** WebSocket endpoints require the token as a query parameter (browser limitation). */
export function eventsURL(projectId?: string): string {
  const params = authParams();
  if (projectId) params.set('projectId', projectId);
  return websocketURL('/api/events', params);
}

export function terminalURL(projectId: string, cols = 80, rows = 24): string {
  const params = authParams();
  params.set('cols', String(cols));
  params.set('rows', String(rows));
  return websocketURL(`/api/projects/${encodeURIComponent(projectId)}/terminal`, params);
}

export const api = {
  list: async (): Promise<ProjectView[]> => {
    const result = await request<{ projects: ProjectView[] }>('/projects');
    return result.projects;
  },
  get: (id: string): Promise<ProjectView> =>
    request<ProjectView>(`/projects/${encodeURIComponent(id)}`),
  create: (input: CreateProjectInput): Promise<ProjectView> =>
    request<ProjectView>('/projects', { method: 'POST', body: JSON.stringify(input) }),
  update: (id: string, patch: UpdateProjectInput): Promise<ProjectView> =>
    request<ProjectView>(`/projects/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify(patch),
    }),
  remove: (id: string): Promise<void> =>
    request<void>(`/projects/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  start: (id: string): Promise<ProjectView> =>
    request<ProjectView>(`/projects/${encodeURIComponent(id)}/start`, { method: 'POST' }),
  stop: (id: string): Promise<ProjectView> =>
    request<ProjectView>(`/projects/${encodeURIComponent(id)}/stop`, { method: 'POST' }),
  restart: (id: string): Promise<ProjectView> =>
    request<ProjectView>(`/projects/${encodeURIComponent(id)}/restart`, { method: 'POST' }),
  logs: async (id: string, options: { limit?: number; after?: number } = {}): Promise<LogLine[]> => {
    const params = new URLSearchParams({ limit: String(options.limit ?? 500) });
    if (options.after !== undefined) params.set('after', String(options.after));
    const result = await request<{ lines: LogLine[] }>(
      `/projects/${encodeURIComponent(id)}/logs?${params.toString()}`,
    );
    return result.lines;
  },
  info: (): Promise<CoreInfo> => request<CoreInfo>('/info'),
  health: (): Promise<Health> => request<Health>('/health'),
  rootCA: (): Promise<string> => request<string>('/tls/root'),
  listDirectories: (path?: string): Promise<DirectoryListing> => {
    const params = path?.trim() ? `?path=${encodeURIComponent(path)}` : '';
    return request<DirectoryListing>(`/fs/directories${params}`);
  },
};

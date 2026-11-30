import { request } from './api';
import type {
  DatabaseConnection,
  DatabaseConnectionInput,
  DatabaseInfo,
  ImportApplyInput,
} from './types';

const BASE = '/modules/databases';

function connectionPath(id: string): string {
  return `${BASE}/connections/${encodeURIComponent(id)}`;
}

function databasePath(id: string, name: string): string {
  return `${connectionPath(id)}/databases/${encodeURIComponent(name)}`;
}

export const dbApi = {
  list: (projectId?: string): Promise<DatabaseConnection[]> => {
    const query = projectId ? `?projectId=${encodeURIComponent(projectId)}` : '';
    return request<DatabaseConnection[]>(`${BASE}/connections${query}`);
  },
  create: (input: DatabaseConnectionInput): Promise<DatabaseConnection> =>
    request<DatabaseConnection>(`${BASE}/connections`, {
      method: 'POST',
      body: JSON.stringify(input),
    }),
  get: (id: string): Promise<DatabaseConnection> => request<DatabaseConnection>(connectionPath(id)),
  update: (id: string, input: DatabaseConnectionInput): Promise<DatabaseConnection> =>
    request<DatabaseConnection>(connectionPath(id), {
      method: 'PATCH',
      body: JSON.stringify(input),
    }),
  remove: (id: string): Promise<void> =>
    request<void>(connectionPath(id), { method: 'DELETE' }),
  test: (id: string): Promise<void> =>
    request<void>(`${connectionPath(id)}/test`, { method: 'POST' }),
  link: (id: string, projectId: string): Promise<void> =>
    request<void>(`${connectionPath(id)}/projects/${encodeURIComponent(projectId)}`, {
      method: 'POST',
    }),
  unlink: (id: string, projectId: string): Promise<void> =>
    request<void>(`${connectionPath(id)}/projects/${encodeURIComponent(projectId)}`, {
      method: 'DELETE',
    }),
  listDatabases: async (id: string): Promise<DatabaseInfo[]> => {
    const result = await request<{ databases: DatabaseInfo[] }>(
      `${connectionPath(id)}/databases`,
    );
    return result.databases;
  },
  createDatabase: (id: string, name: string): Promise<void> =>
    request<void>(`${connectionPath(id)}/databases`, {
      method: 'POST',
      body: JSON.stringify({ name }),
    }),
  deleteDatabase: (id: string, name: string, confirmName: string): Promise<void> =>
    request<void>(databasePath(id, name), {
      method: 'DELETE',
      body: JSON.stringify({ confirmName }),
    }),
  exportDatabase: (id: string, name: string): Promise<string> =>
    request<string>(`${databasePath(id, name)}/export`),
  uploadChunk: (
    id: string,
    name: string,
    sessionId: string,
    chunk: Uint8Array<ArrayBuffer>,
  ): Promise<void> =>
    request<void>(`${databasePath(id, name)}/import/upload`, {
      method: 'POST',
      headers: { 'X-Jarvis-Upload-Session': sessionId },
      body: chunk,
    }),
  applyImport: (
    id: string,
    name: string,
    sessionId: string,
    input: ImportApplyInput,
  ): Promise<void> =>
    request<void>(
      `${databasePath(id, name)}/import/${encodeURIComponent(sessionId)}/apply`,
      { method: 'POST', body: JSON.stringify(input) },
    ),
};

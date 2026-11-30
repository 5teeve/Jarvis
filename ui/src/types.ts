export type ProjectType = 'php' | 'node' | 'java' | 'other';
export type ProjectStatus = 'stopped' | 'starting' | 'running' | 'error';

export interface ProjectView {
  id: string;
  name: string;
  dir: string;
  type: ProjectType;
  command: string;
  env: Record<string, string>;
  port: number;
  domain: string;
  createdAt: string;
  updatedAt: string;
  status: ProjectStatus;
  pid?: number;
  startedAt?: string;
  exitCode?: number;
  lastError?: string;
}

export interface CreateProjectInput {
  dir: string;
  name?: string;
  type?: ProjectType;
  command?: string;
  env?: Record<string, string>;
  port?: number;
  domain?: string;
}

export interface UpdateProjectInput {
  name?: string;
  dir?: string;
  type?: ProjectType;
  command?: string;
  env?: Record<string, string>;
  port?: number;
  domain?: string;
}

export interface LogLine {
  seq: number;
  time: string;
  stream: string;
  text: string;
}

export interface EventFrame {
  seq: number;
  type: string;
  projectId?: string;
  time: string;
  status?: ProjectStatus;
  pid?: number;
  stream?: string;
  line?: string;
  exitCode?: number;
  message?: string;
}

export interface ProxyStatus {
  enabled: boolean;
  ok: boolean;
  httpPort: number;
  httpsPort: number;
  error?: string;
  rootCa: string;
}

export interface CoreInfo {
  version: string;
  listen: string;
  dataDir: string;
  domainSuffix: string;
  httpPort: number;
  httpsPort: number;
  proxy: ProxyStatus;
  dnsConfigPath: string;
}

export interface Health {
  status: string;
  version: string;
}

export type DatabaseEngine = 'sqlite' | 'mysql' | 'postgres';

export interface DatabaseConnection {
  id: string;
  name: string;
  engine: DatabaseEngine;
  host: string;
  port: number;
  user: string;
  database: string;
  path: string;
  hasPassword: boolean;
  createdAt: string;
  updatedAt: string;
}

export interface DatabaseConnectionInput {
  name: string;
  engine: DatabaseEngine;
  host: string;
  port: number;
  user: string;
  password: string;
  database: string;
  path: string;
}

export interface DatabaseInfo {
  name: string;
  tables: number;
}

export interface DumpColumn {
  name: string;
  type: string;
  nullable: boolean;
  primaryKey: boolean;
}

export interface DumpTable {
  name: string;
  columns: DumpColumn[];
  rows: unknown[][];
}

export interface DatabaseDump {
  format: string;
  source: {
    engine: DatabaseEngine;
    database: string;
    exportedAt: string;
  };
  tables: DumpTable[];
}

export type ImportMode = 'create' | 'overwrite';

export interface ImportApplyInput {
  mode: ImportMode;
  targetName?: string;
  confirmName?: string;
}

export interface ApiErrorBody {
  code: string;
  message: string;
}

export type TerminalClientMessage =
  | { type: 'input'; data: string }
  | { type: 'resize'; cols: number; rows: number };

export type TerminalServerMessage =
  | { type: 'exit'; code: number }
  | { type: 'error'; message: string };

export interface DirectoryEntry {
  name: string;
  path: string;
}

export interface DirectoryListing {
  path: string;
  parent: string | null;
  entries: DirectoryEntry[];
}

declare global {
  interface Window {
    /** Injected by the Tauri shell; never exposed in a navigation URL. */
    __JARVIS_TOKEN__?: string;
  }
}

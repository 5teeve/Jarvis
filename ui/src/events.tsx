import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';

import { eventsURL } from './api';
import { useAuth } from './auth';
import type { EventFrame, LogLine, ProjectStatus } from './types';

const RECONNECT_DELAYS = [1000, 2000, 5000] as const;
const MAX_LINES = 500;
const STATUSES: readonly ProjectStatus[] = ['stopped', 'starting', 'running', 'error'];

export type ConnectionState = 'offline' | 'connecting' | 'open' | 'reconnecting';

interface EventsContextValue {
  connection: ConnectionState;
  statuses: Readonly<Record<string, ProjectStatus>>;
  logsByProject: Readonly<Record<string, LogLine[]>>;
  lastEvent?: EventFrame;
  subscribeLogs: (projectId: string, listener: (line: LogLine) => void) => () => void;
}

const EventsContext = createContext<EventsContextValue | null>(null);

function isProjectStatus(value: string | undefined): value is ProjectStatus {
  return STATUSES.includes(value as ProjectStatus);
}

export function EventsProvider({ children }: { children: ReactNode }) {
  const { token, status: authStatus } = useAuth();
  const [connection, setConnection] = useState<ConnectionState>('offline');
  const [statuses, setStatuses] = useState<Record<string, ProjectStatus>>({});
  const [logsByProject, setLogsByProject] = useState<Record<string, LogLine[]>>({});
  const [lastEvent, setLastEvent] = useState<EventFrame | undefined>();
  const listeners = useRef(new Map<string, Set<(line: LogLine) => void>>());

  useEffect(() => {
    if (!token || authStatus !== 'authenticated') {
      setConnection('offline');
      return;
    }

    let disposed = false;
    let socket: WebSocket | undefined;
    let timer: number | undefined;
    let failures = 0;

    const scheduleReconnect = (connect: () => void) => {
      setConnection('reconnecting');
      const index = Math.min(Math.max(failures - 1, 0), RECONNECT_DELAYS.length - 1);
      const delay = RECONNECT_DELAYS[index] ?? 5000;
      timer = window.setTimeout(connect, delay);
    };

    const connect = () => {
      if (disposed) return;
      setConnection(failures === 0 ? 'connecting' : 'reconnecting');

      let ws: WebSocket;
      try {
        ws = new WebSocket(eventsURL());
      } catch {
        failures += 1;
        scheduleReconnect(connect);
        return;
      }
      socket = ws;

      ws.onopen = () => {
        failures = 0;
        setConnection('open');
      };

      ws.onmessage = (message: MessageEvent<string>) => {
        if (typeof message.data !== 'string') return;
        let frame: EventFrame;
        try {
          frame = JSON.parse(message.data) as EventFrame;
        } catch {
          return;
        }
        if (!frame || typeof frame !== 'object') return;
        setLastEvent(frame);

        const id = frame.projectId;
        if (id && (frame.type === 'status' || frame.type === 'snapshot') && isProjectStatus(frame.status)) {
          const next = frame.status;
          setStatuses((current) => (current[id] === next ? current : { ...current, [id]: next }));
        }

        if (id && frame.type === 'log') {
          const line: LogLine = {
            seq: frame.seq,
            time: frame.time,
            stream: frame.stream || 'stdout',
            text: frame.line ?? '',
          };
          setLogsByProject((current) => ({
            ...current,
            [id]: [...(current[id] ?? []), line].slice(-MAX_LINES),
          }));
          listeners.current.get(id)?.forEach((listener) => listener(line));
        }
      };

      // Every close (including a failed handshake) goes through the same backoff.
      ws.onclose = () => {
        if (disposed) return;
        socket = undefined;
        failures += 1;
        scheduleReconnect(connect);
      };
    };

    connect();
    return () => {
      disposed = true;
      if (timer !== undefined) window.clearTimeout(timer);
      socket?.close();
    };
  }, [token, authStatus]);

  const subscribeLogs = useCallback(
    (projectId: string, listener: (line: LogLine) => void) => {
      let set = listeners.current.get(projectId);
      if (!set) {
        set = new Set();
        listeners.current.set(projectId, set);
      }
      set.add(listener);
      return () => {
        set?.delete(listener);
        if (set?.size === 0) listeners.current.delete(projectId);
      };
    },
    [],
  );

  const value = useMemo<EventsContextValue>(
    () => ({ connection, statuses, logsByProject, lastEvent, subscribeLogs }),
    [connection, statuses, logsByProject, lastEvent, subscribeLogs],
  );

  return <EventsContext.Provider value={value}>{children}</EventsContext.Provider>;
}

export function useEvents(): EventsContextValue {
  const context = useContext(EventsContext);
  if (!context) throw new Error('useEvents doit être utilisé dans EventsProvider.');
  return context;
}

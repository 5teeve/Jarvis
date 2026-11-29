import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from 'react';

import { api, clearToken, getToken, onUnauthorized, setToken } from './api';
import type { CoreInfo } from './types';

export type AuthStatus = 'loading' | 'authenticated' | 'unauthenticated';

interface AuthContextValue {
  status: AuthStatus;
  token?: string;
  info?: CoreInfo;
  signIn: (value: string) => Promise<boolean>;
  signOut: () => void;
  refreshInfo: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<AuthStatus>(() => (getToken() ? 'loading' : 'unauthenticated'));
  const [token, setCurrentToken] = useState<string | undefined>(getToken);
  const [info, setInfo] = useState<CoreInfo | undefined>();

  useEffect(() => {
    if (!getToken()) return;
    let active = true;
    void api
      .info()
      .then((value) => {
        if (!active) return;
        setInfo(value);
        setCurrentToken(getToken());
        setStatus('authenticated');
      })
      .catch(() => {
        if (!active) return;
        setInfo(undefined);
        setStatus('unauthenticated');
      });
    return () => {
      active = false;
    };
  }, []);

  useEffect(
    () =>
      onUnauthorized(() => {
        setCurrentToken(undefined);
        setInfo(undefined);
        setStatus('unauthenticated');
      }),
    [],
  );

  const signIn = useCallback(async (candidate: string): Promise<boolean> => {
    setToken(candidate);
    try {
      const verified = await api.info();
      setInfo(verified);
      setCurrentToken(getToken());
      setStatus('authenticated');
      return true;
    } catch {
      clearToken();
      setCurrentToken(undefined);
      setInfo(undefined);
      setStatus('unauthenticated');
      return false;
    }
  }, []);

  const signOut = useCallback(() => {
    clearToken();
    setCurrentToken(undefined);
    setInfo(undefined);
    setStatus('unauthenticated');
  }, []);

  const refreshInfo = useCallback(async () => {
    setInfo(await api.info());
  }, []);

  const value = useMemo<AuthContextValue>(
    () => ({ status, token, info, signIn, signOut, refreshInfo }),
    [status, token, info, signIn, signOut, refreshInfo],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const context = useContext(AuthContext);
  if (!context) throw new Error('useAuth doit être utilisé dans AuthProvider.');
  return context;
}

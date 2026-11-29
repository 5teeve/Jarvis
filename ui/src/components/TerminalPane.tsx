import { FitAddon } from '@xterm/addon-fit';
import { Terminal, type ITheme } from '@xterm/xterm';
import '@xterm/xterm/css/xterm.css';
import { useEffect, useRef, useState } from 'react';

import { terminalURL } from '../api';
import { errorMessage } from '../helpers';
import type { TerminalClientMessage, TerminalServerMessage } from '../types';
import { Button } from '../ui';

type Color = [number, number, number];
type TerminalState = 'connecting' | 'open' | 'closed';

const STATE_LABELS: Record<TerminalState, { shape: string; label: string }> = {
  connecting: { shape: '◐', label: 'Connexion' },
  open: { shape: '●', label: 'Connecté' },
  closed: { shape: '○', label: 'Déconnecté' },
};

function readToken(name: string, fallback: string): string {
  const value = getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  return value || fallback;
}

function parseColor(value: string): Color | undefined {
  const hex = /^#([0-9a-f]{3}|[0-9a-f]{6}|[0-9a-f]{8})$/i.exec(value.trim());
  if (hex?.[1]) {
    const digits = hex[1];
    if (digits.length === 3) {
      return [
        Number.parseInt(`${digits[0]}${digits[0]}`, 16),
        Number.parseInt(`${digits[1]}${digits[1]}`, 16),
        Number.parseInt(`${digits[2]}${digits[2]}`, 16),
      ];
    }
    return [
      Number.parseInt(digits.slice(0, 2), 16),
      Number.parseInt(digits.slice(2, 4), 16),
      Number.parseInt(digits.slice(4, 6), 16),
    ];
  }
  const rgb = /^rgba?\(\s*(\d+)[,\s]+(\d+)[,\s]+(\d+)/i.exec(value.trim());
  if (rgb?.[1] && rgb[2] && rgb[3]) {
    return [Number(rgb[1]), Number(rgb[2]), Number(rgb[3])];
  }
  return undefined;
}

function mix(from: Color, to: Color, weight: number): string {
  const [fromRed, fromGreen, fromBlue] = from;
  const [toRed, toGreen, toBlue] = to;
  const channel = (start: number, end: number) => Math.round(start + (end - start) * weight);
  return `rgb(${channel(fromRed, toRed)}, ${channel(fromGreen, toGreen)}, ${channel(fromBlue, toBlue)})`;
}

/** Thème xterm entièrement dérivé des tokens (dégradé de gris, aucune couleur codée en dur). */
function terminalTheme(): ITheme {
  const bodyStyle = getComputedStyle(document.body);
  const background = readToken('--bg-base', bodyStyle.backgroundColor);
  const foreground = readToken('--text-primary', bodyStyle.color);
  const base = parseColor(background);
  const ink = parseColor(foreground);
  if (!base || !ink) {
    return {
      background,
      foreground,
      cursor: foreground,
      cursorAccent: background,
      selectionBackground: background,
      selectionForeground: foreground,
      black: background,
      white: foreground,
      brightBlack: background,
      brightWhite: foreground,
    };
  }

  const gray = (step: number) => mix(base, ink, step / 15);
  return {
    background,
    foreground,
    cursor: foreground,
    cursorAccent: background,
    selectionBackground: gray(3),
    selectionForeground: foreground,
    black: gray(0),
    red: gray(4),
    green: gray(6),
    yellow: gray(8),
    blue: gray(10),
    magenta: gray(12),
    cyan: gray(14),
    white: gray(15),
    brightBlack: gray(2),
    brightRed: gray(5),
    brightGreen: gray(7),
    brightYellow: gray(9),
    brightBlue: gray(11),
    brightMagenta: gray(13),
    brightCyan: gray(14),
    brightWhite: gray(15),
  };
}

function serverMessage(raw: string): TerminalServerMessage | undefined {
  try {
    const value = JSON.parse(raw) as Partial<TerminalServerMessage> | null;
    if (value?.type === 'exit' && typeof value.code === 'number') {
      return { type: 'exit', code: value.code };
    }
    if (value?.type === 'error' && typeof value.message === 'string') {
      return { type: 'error', message: value.message };
    }
  } catch {
    // Sortie brute du PTY : ce n'est pas un message de protocole.
  }
  return undefined;
}

export default function TerminalPane({
  projectId,
  active = true,
}: {
  projectId: string;
  active?: boolean;
}) {
  const container = useRef<HTMLDivElement>(null);
  const connect = useRef<() => void>(() => {});
  const fitAndResize = useRef<() => void>(() => {});
  const focusTerminal = useRef<() => void>(() => {});
  const [state, setState] = useState<TerminalState>('connecting');
  const [message, setMessage] = useState<string | undefined>();

  useEffect(() => {
    const element = container.current;
    if (!element) return;

    const terminal = new Terminal({
      fontFamily: "'IBM Plex Mono', ui-monospace, monospace",
      fontSize: 13,
      cursorBlink: true,
      convertEol: true,
      scrollback: 1000,
      theme: terminalTheme(),
    });
    const fit = new FitAddon();
    terminal.loadAddon(fit);
    terminal.open(element);
    try {
      fit.fit();
    } catch {
      // Le conteneur peut être masqué au premier rendu ; ResizeObserver retry.
    }

    let socket: WebSocket | undefined;
    let disposed = false;

    const sendResize = () => {
      if (socket?.readyState !== WebSocket.OPEN) return;
      const payload: TerminalClientMessage = {
        type: 'resize',
        cols: terminal.cols,
        rows: terminal.rows,
      };
      socket.send(JSON.stringify(payload));
    };

    const resize = () => {
      try {
        fit.fit();
      } catch {
        return;
      }
      sendResize();
    };
    fitAndResize.current = resize;
    focusTerminal.current = () => terminal.focus();

    const observer = new ResizeObserver(() => {
      if (element.clientWidth > 0 && element.clientHeight > 0) resize();
    });
    observer.observe(element);

    const input = terminal.onData((data) => {
      if (socket?.readyState !== WebSocket.OPEN) return;
      const payload: TerminalClientMessage = { type: 'input', data };
      socket.send(JSON.stringify(payload));
    });

    const colorScheme = window.matchMedia('(prefers-color-scheme: dark)');
    const refreshTheme = () => {
      terminal.options.theme = terminalTheme();
    };
    colorScheme.addEventListener('change', refreshTheme);

    const open = () => {
      if (disposed) return;
      socket?.close();
      setState('connecting');
      setMessage(undefined);
      terminal.write('\r\n— Connexion au terminal —\r\n');

      let ws: WebSocket;
      try {
        ws = new WebSocket(terminalURL(projectId, terminal.cols, terminal.rows));
      } catch (cause) {
        setState('closed');
        setMessage(errorMessage(cause));
        return;
      }
      ws.binaryType = 'arraybuffer';
      socket = ws;

      ws.onopen = () => {
        if (disposed) return;
        setState('open');
        resize();
        terminal.focus();
      };

      ws.onmessage = (event: MessageEvent<string | ArrayBuffer | Blob>) => {
        if (disposed) return;
        if (typeof event.data === 'string') {
          const control = serverMessage(event.data);
          if (control?.type === 'exit') {
            setState('closed');
            setMessage(`Session terminée (code ${control.code}).`);
            return;
          }
          if (control?.type === 'error') {
            setMessage(control.message);
            return;
          }
          terminal.write(event.data);
          return;
        }
        if (event.data instanceof ArrayBuffer) {
          terminal.write(new Uint8Array(event.data));
          return;
        }
        void event.data
          .arrayBuffer()
          .then((buffer) => {
            if (!disposed) terminal.write(new Uint8Array(buffer));
          })
          .catch(() => {
            // Ignore les fragmentsillis inutilisables.
          });
      };

      ws.onerror = () => {
        if (!disposed) setMessage('Connexion au terminal impossible.');
      };

      ws.onclose = () => {
        if (disposed || socket !== ws) return;
        socket = undefined;
        setState((current) => (current === 'closed' ? current : 'closed'));
        setMessage((current) => current ?? 'Connexion au terminal fermée.');
      };
    };

    connect.current = open;
    open();

    return () => {
      disposed = true;
      connect.current = () => {};
      fitAndResize.current = () => {};
      focusTerminal.current = () => {};
      observer.disconnect();
      input.dispose();
      colorScheme.removeEventListener('change', refreshTheme);
      socket?.close();
      socket = undefined;
      terminal.dispose();
    };
  }, [projectId]);

  useEffect(() => {
    if (!active) return;
    // Le conteneur redevient visible : recalculer la taille puis rendre le focus.
    const frame = requestAnimationFrame(() => {
      fitAndResize.current();
      focusTerminal.current();
    });
    return () => cancelAnimationFrame(frame);
  }, [active]);

  const { shape, label } = STATE_LABELS[state];

  return (
    <section aria-labelledby="terminal-title">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 id="terminal-title" className="text-md font-semibold">
            Terminal
          </h2>
          <p className="text-sm text-text-muted" role="status">
            <span aria-hidden="true">{shape}</span> {label}
          </p>
        </div>
        <Button
          size="sm"
          variant="secondary"
          aria-label="Reconnecter le terminal du projet"
          onClick={() => connect.current()}
        >
          Reconnecter
        </Button>
      </div>
      {message && (
        <p role="status" className="mt-2 text-sm">
          {message}
        </p>
      )}
      <div
        ref={container}
        className="mt-3 h-96 overflow-hidden rounded-panel border border-border bg-bg-base p-2"
        aria-label="Émulateur de terminal"
      />
      <p className="mt-2 text-sm text-text-muted">
        La session du shell se ferme lorsque vous quittez la page du projet.
      </p>
    </section>
  );
}

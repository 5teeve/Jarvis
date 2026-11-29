import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';

import App from './App';
import { AuthProvider } from './auth';
import { EventsProvider } from './events';
import { ToastProvider } from './ui';

import './styles.css';

const root = document.getElementById('root');
if (!root) throw new Error('Élément #root introuvable.');

createRoot(root).render(
  <StrictMode>
    <AuthProvider>
      <ToastProvider>
        <EventsProvider>
          <App />
        </EventsProvider>
      </ToastProvider>
    </AuthProvider>
  </StrictMode>,
);

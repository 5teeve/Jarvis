# Jarvis

Application desktop pour Ubuntu qui regroupe la gestion des projets de développement exécutés en local.

Jarvis lance et arrête des projets PHP, Node ou Java, attribue un port à chacun, leur donne un domaine local avec HTTPS (par exemple `projet.mg`) et ouvre un terminal dans leur dossier. Il permet aussi d'administrer les bases de données MySQL, PostgreSQL et SQLite déjà installées, d'ouvrir les projets depuis un téléphone ou un autre PC du réseau local, et d'afficher un récap de la journée.

Le cœur est un service en Go qui continue de faire tourner les projets quand la fenêtre est fermée. L'interface est en React, la fenêtre desktop en Tauri, et le proxy HTTPS repose sur Caddy.

Le projet est en cours de conception. Le cahier des charges se trouve dans `docs/cahier-des-charges.md`.

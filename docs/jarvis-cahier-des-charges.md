# Cahier des charges — Jarvis

Version 1.1 · 29 novembre 2026 · Statut : cahier, stack, design system (noir et blanc) et nom validés

## 1. Contexte et objectif

Jarvis est une application desktop personnelle, sous Ubuntu, qui regroupe en un seul endroit la gestion des projets de développement exécutés en local : lancement, ports, domaines, HTTPS, bases de données, terminal et organisation de la journée.

Problème visé : jongler entre terminaux, dossiers, ports (`localhost:8000`...) et fichiers de configuration pour chaque projet.

Utilisateur unique : le développeur lui-même.

## 2. Périmètre

**Inclus (V1)** : gestion de projets multi-langages, domaines locaux + HTTPS, terminal intégré, bases de données, accès depuis le réseau local, récap du jour.

**Exclu** : éditeur de code intégré, installation des runtimes (PHP, Node, JDK...), multi-utilisateur, distribution publique, gestion de machines distantes, tunnel en ligne (prévu plus tard).

## 3. Hypothèses à valider

- « Plusieurs serveurs » désigne les serveurs locaux des différents projets. La gestion de machines distantes (SSH) est reportée à une version ultérieure.
- Pour les bases de données, l'appli **se connecte** à MySQL, PostgreSQL et SQLite déjà installés (client d'administration). Démarrer et arrêter ces services est reporté.
- L'accès au panel depuis le réseau est désactivé par défaut et protégé par mot de passe ou jeton une fois activé.

## 4. Architecture retenue

- **Cœur** : service en arrière-plan écrit en **Go**, qui tourne sous l'utilisateur normal. Il gère processus, ports, proxy, terminal et bases de données.
- **Interface** : application web servie par le cœur.
- **Fenêtre desktop** : coquille **Tauri** autour de l'interface, remplaçable sans toucher au cœur.
- **Proxy, domaines, HTTPS** : **Caddy** embarqué (certificats locaux automatiques).
- **DNS local** : **dnsmasq**, configuré à l'installation, pour résoudre les domaines depuis les autres appareils.
- **Modules** : chaque fonction est un module branché sur le cœur.
- Les projets continuent de tourner quand la fenêtre est fermée.
- Stack détaillée : section 11. Design system : section 12.

## 5. Exigences fonctionnelles

**Cœur**
- **F1. Fiche projet** : nom, dossier, type (PHP, Node, Java, autre), commande de lancement, variables d'environnement, port attribué automatiquement.
- **F2. Cycle de vie** : démarrer, arrêter (avec ses processus enfants), redémarrer ; statut en direct ; logs en direct ; détection d'un port déjà utilisé ; détection d'un crash.
- **F3. Domaine local + HTTPS** : un domaine personnalisé par projet (ex. `projet.mg`) avec certificat valide, sans configuration manuelle.
- **F4. Terminal intégré** : un terminal par projet, ouvert dans son dossier ; ouverture du dossier et de l'éditeur habituel.

**Modules**
- **F5. Bases de données** : lister, créer, supprimer, importer, exporter (MySQL, PostgreSQL, SQLite).
- **F6. Accès réseau local** : URL de chaque projet utilisable depuis un téléphone ou un autre PC ; activation optionnelle du panel sur le réseau, avec authentification.
- **F7. Récap du jour** : projets en cours, temps passé, dernière branche git, 3 ou 4 tâches courtes ; alimenté surtout automatiquement, sans agenda.
- **F8. Tunnel en ligne** : hors V1.

## 6. Exigences non fonctionnelles

- **Privilèges** : pas de root permanent. Ports 80/443 via une capacité accordée une fois au binaire (`setcap cap_net_bind_service`) ; certificat local installé une seule fois.
- **Sécurité** : le panel donne accès à un terminal. Il écoute par défaut uniquement sur la machine locale ; l'ouverture au réseau est explicite et authentifiée.
- **Robustesse** : un projet planté n'affecte pas les autres ni le cœur ; arrêt propre des processus enfants.
- **Légèreté** : cœur sobre en mémoire, démarrage rapide.
- **Extensibilité** : ajouter un module ne doit pas modifier le cœur.
- **Configuration** : stockée localement, sauvegardable et restaurable.

## 7. Contraintes

- Système : Ubuntu principalement.
- Utilise les runtimes déjà installés ; n'en installe aucun.
- Le HTTPS sur d'autres appareils exige d'y installer l'autorité de certification locale.
- Les domaines locaux sur d'autres appareils exigent que le DNS local leur soit proposé.

## 8. Livraison par étapes

1. Cœur : F1, F2.
2. Domaines et HTTPS : F3.
3. Interface web et fenêtre desktop, terminal : F4.
4. Bases de données : F5.
5. Accès réseau : F6.
6. Récap du jour : F7.
7. Tunnel : F8 (plus tard).

## 9. Critères d'acceptation (V1)

- Ajouter un projet, le lancer et l'ouvrir sur `https://nom.mg` en moins de 2 minutes, sans éditer de fichier à la main.
- Deux projets de types différents tournent en parallèle sur des ports distincts.
- Arrêter un projet ne laisse aucun processus enfant actif.
- Un projet reste actif après la fermeture de la fenêtre.
- Un téléphone du même réseau ouvre un projet via son domaine local.
- Aucune opération courante ne demande de relancer l'appli avec root.

## 10. Laissé au constructeur

Structure interne du code, format de stockage de la configuration, détails de l'interface (aucun mockup pour l'instant), mécanisme exact de branchement des modules.

## 11. Stack technique

Choix faits par moi, à valider à la lecture.

| Couche | Technologie | Rôle |
|--------|-------------|------|
| Cœur | **Go** | Service en arrière-plan : processus, ports, proxy, terminal, BDD, API |
| Proxy / HTTPS | **Caddy** (embarqué en bibliothèque) | Domaines locaux, certificats locaux automatiques |
| DNS local | **dnsmasq** | Résolution des domaines pour les autres appareils |
| Processus | Bibliothèque standard Go (`os/exec`, groupes de processus Unix) | Lancer, arrêter proprement, lire les logs |
| Terminal | **creack/pty** + WebSocket côté cœur, **xterm.js** côté interface | Terminal intégré par projet |
| Configuration | **SQLite** (pilote Go sans CGO) | Fiches projets, tâches, historique de sessions |
| Accès BDD | Pilotes Go : MySQL, PostgreSQL (`pgx`), SQLite | Module bases de données |
| API cœur ↔ interface | HTTP/JSON + WebSocket (logs, statuts, terminal) | Communication temps réel |
| Interface | **React + TypeScript + Vite** | Application web servie par le cœur |
| Style | **Tailwind CSS** + variables CSS (tokens) + **Radix UI** (primitives accessibles) | Implémentation du design system |
| Fenêtre desktop | **Tauri 2** | Coquille autour de l'interface, remplaçable |
| Git | Appel du binaire `git` installé | Dernière branche, état pour le récap |
| Packaging | Paquet `.deb` | Installation, `setcap`, configuration dnsmasq |

## 12. Design system

Direction demandée : **minimaliste, noir et blanc, très lisible**. Peu d'éléments, aucune couleur, aucune décoration. Tout style passe par des tokens, jamais de valeur codée en dur.

### 12.1 Principes

- **Noir, blanc et gris uniquement.** L'action principale se distingue par l'inversion : fond noir et texte blanc en thème clair, l'inverse en thème sombre.
- **Structure par l'espace et par de fines bordures**, sans ombres, sans dégradés, sans cartes empilées partout.
- **L'état se lit par la forme et par un mot**, jamais par la couleur : pastille pleine, vide, mi-pleine ou triangle, toujours avec un libellé.
- **Lisibilité d'abord** : contraste élevé, texte courant jamais plus petit que 13 px, zones cliquables d'au moins 32 px de haut.
- **Pas de mouvement qui n'est pas déclenché par l'utilisateur.** Seules les réponses à une action (ouverture, confirmation) sont animées, brièvement.
- **Texte en minuscules avec majuscule initiale**, verbes d'action clairs ("Démarrer", "Arrêter"), le même mot dans tout le parcours.
- **Thème** : suit le réglage du système (clair ou sombre), avec les mêmes noms de tokens.

### 12.2 Tokens

**Couleurs** (noir, blanc et gris ; contraste à vérifier à la construction)

| Token | Usage | Clair | Sombre |
|-------|-------|-------|--------|
| `bg-base` | Fond de l'application | `#FFFFFF` | `#0A0A0A` |
| `bg-surface` | Panneaux, dialogues | `#F5F5F5` | `#141414` |
| `border` | Séparateurs, contours | `#D4D4D4` | `#3A3A3A` |
| `text-primary` | Texte principal, focus, action principale | `#0A0A0A` | `#F5F5F5` |
| `text-muted` | Texte secondaire | `#595959` | `#A3A3A3` |
| `text-on-primary` | Texte sur l'action principale | `#FFFFFF` | `#0A0A0A` |

**États sans couleur** (les quatre états de projet)

| État | Signe | Libellé | Renfort |
|------|-------|---------|---------|
| Lancé | ● pastille pleine | En cours | — |
| Arrêté | ○ pastille vide | Arrêté | Texte en `text-muted` |
| Démarrage | ◐ pastille mi-pleine | Démarrage | — |
| Erreur | ▲ triangle | Erreur | Texte en graisse 600 et contour plus épais |

**Typographie** : une seule famille, **IBM Plex Sans** pour l'interface et **IBM Plex Mono** pour le code, les logs, le terminal et les URL. Repli sur la police système.

| Token | Taille / interligne | Usage |
|-------|--------------------|-------|
| `text-sm` | 13 / 20 | Corps par défaut, métadonnées |
| `text-md` | 15 / 22 | Titres de section |
| `text-lg` | 20 / 28 | Titre de page |

Graisses : 400 et 600 seulement. Lignes de texte de moins de 80 caractères.

**Espacement** : échelle de 4 px (`1`=4, `2`=8, `3`=12, `4`=16, `6`=24, `8`=32).
**Rayons** : 4 px pour les contrôles, 6 px pour les panneaux, rien d'autre.
**Ombres** : aucune. Les dialogues se distinguent par un fond assombri derrière eux.
**Mouvement** : 120 ms, `ease-out`, uniquement en réponse à une action. Mouvement réduit respecté.

### 12.3 Composants

Chaque composant définit variantes, états (défaut, survol, actif, désactivé, chargement, erreur), tailles et accessibilité.

| Composant | Variantes et remarques |
|-----------|----------------------|
| **Button** | primary (fond inversé), secondary (contour), ghost, danger ; tailles sm, md |
| **IconButton** | Démarrer, arrêter, redémarrer ; libellé accessible obligatoire |
| **StatusBadge** | ● En cours, ○ Arrêté, ◐ Démarrage, ▲ Erreur ; forme + libellé |
| **ProjectRow** | Ligne compacte : nom, type, port, domaine, statut, actions |
| **UrlTag** | URL locale en police mono, copie en un clic |
| **LogViewer** | Police mono, défilement automatique avec pause, filtre |
| **TerminalPane** | xterm.js, thème dérivé des tokens |
| **Input / Select / Switch** | Libellé, aide, erreur en ligne |
| **Tabs** | Journaux, terminal, base de données, configuration |
| **Sidebar** | Liste des projets, modules, réglages |
| **DataTable** | Module bases de données ; tri, pagination |
| **Dialog** | Actions destructrices avec confirmation |
| **Toast** | Retour bref ; l'erreur persistante reste en ligne |
| **EmptyState** | Une phrase et une action |

### 12.4 Motifs

- **Liste de lignes plutôt que grille de cartes** : plus dense, plus lisible pour comparer des projets.
- **Accueil** : état des projets, quelques tâches du jour, dernière session.
- **Détail d'un projet** : en-tête (nom, statut, actions) puis onglets.
- **Création de projet** : un seul champ obligatoire (le dossier), le reste est déduit ou modifiable ensuite.
- **Erreurs** : dites ce qui s'est passé et comment corriger, sans s'excuser, près de l'élément concerné.
- **Densité** : compacte par défaut.

### 12.5 Accessibilité et clavier

- Contraste du texte courant visé à 7:1 (niveau AAA) dans les deux thèmes ; focus visible : contour de 2 px en `text-primary` avec un décalage de 2 px.
- Tout est utilisable au clavier ; Radix UI fournit rôles ARIA et gestion du focus.
- Raccourcis globaux : palette de commandes, démarrer ou arrêter le projet sélectionné, ouvrir le terminal.

### 12.6 Gouvernance

- Les tokens vivent dans un seul fichier de variables CSS ; Tailwind les référence.
- Aucune couleur, taille ou espacement codé en dur dans les composants.
- Un composant n'est ajouté que s'il a deux usages ; sinon on compose l'existant.
- Cette section fixe le langage visuel, pas les écrans : aucun mockup à ce stade.

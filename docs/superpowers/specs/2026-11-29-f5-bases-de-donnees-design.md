# Jarvis — conception F5 (bases de données)

Date : 2026-11-29 · Statut : à approuver · Relecture builder-check effectuée

## 1. Intention

Livrer l'étape F5 du cahier des charges : piloter les bases de données depuis Jarvis — lister, créer, supprimer, importer et exporter — pour SQLite, MySQL et PostgreSQL. Les accès sont déclarés une fois et réutilisables par plusieurs projets. C'est le premier module branché sur le point d'extension prévu dès F1/F2.

## 2. Objectifs

- Un utilisateur déclare une connexion (moteur, hôte/port ou chemin, utilisateur, mot de passe, base par défaut) une seule fois, depuis l'interface.
- Une même connexion, donc une même base, peut être associée à plusieurs projets ; aucun projet n'est propriétaire de la connexion.
- Depuis un projet, l'utilisateur voit les bases de ses connexions associées, et peut en créer, supprimer, importer et exporter.
- L'import crée une base neuve par défaut ; l'écrasement d'une base existante n'est possible que sur confirmation explicite avec le nom saisi à la main.
- Le fonctionnement ne demande ni root permanent, ni installation de runtime, ni binaire externe (`mysqldump`, `pg_dump`, `sqlite3`).
- Le cœur reste inchangé, hormis une ligne d'enregistrement du module dans le point de composition.

## 3. Non-objectifs

- F6 (accès réseau), F7 (récap), F8 (tunnel) : F8 a une branche préparée mais n'est pas implémenté, le cahier le plaçant hors V1.
- Gestion des utilisateurs, privilèges, sauvegardes planifiées ou réplication des serveurs de bases.
- Objets exotiques : procédures stockées, triggers, vues complexes, index spécifiques, partitions, collations propres à un moteur.
- Installation ou démarrage de MySQL/PostgreSQL/SQLite par Jarvis : le serveur doit déjà être joignable et les identifiants fournis.
- Multi-utilisateur, rôles, journal d'audit des opérations de bases.

## 4. Anti-objectifs

- Envoyer un mot de passe dans une réponse API, une URL, un log ou une sauvegarde lisible sans précautions.
- Laisser une commande destructive (`DROP DATABASE`, écrasement) agir sur la base système d'un moteur.
- Modifier le store des projets, le superviseur ou le Caddyfile pour ajouter cette fonctionnalité.
- Introduire des couleurs, ombres ou dégradés dans l'interface ; utiliser les tokens CSS existants.

## 5. Contraintes

- Ubuntu principalement ; le module est écrit en Go et utilise des pilotes embarqués : `modernc.org/sqlite` (SQLite pur Go), `go-sql-driver/mysql` (MySQL), `pgx` (PostgreSQL).
- `module.Module` (`core/internal/module/module.go`) impose `ID()`, `Mount(*http.ServeMux)`, `Start(ctx, Host)`, `Stop(ctx)` ; l'identifiant doit matcher `^[a-z][a-z0-9-]{0,31}$`, donc `databases`.
- `module.Host` donne `DataDir()`, `Logger()`, `DB()`. Le commentaire du package exige d'appeler `DB()` à chaque usage : une restauration peut rouvrir le fichier. Le module ne modifie pas les tables `projects` ni `sessions`.
- Les routes du module sont montées automatiquement sous `/api/modules/databases/` par `cmd/jarvis/main.go`, avec le même jeton Bearer que le reste de l'API ; aucun CORS supplémentaire.
- Le cœur reste lié à `127.0.0.1` ; aucune ouverture réseau n'est introduite ici.
- `go test ./...`, `npm run typecheck` et `npm run build` doivent passer.

## 6. Approches considérées

### Emplacement du module

1. **Module autonome dans le point d'extension existant** (choisi). Ses tables vivent dans le fichier SQLite partagé, préfixées par l'identifiant du module ; il s'enregistre dans `cmd/jarvis/main.go`. Coût : les tables du module apparaissent dans la sauvegarde globale du cœur, ce qui est traité en §7.7.
2. **Fichier SQLite séparé pour le module**. Il offre une sauvegarde indépendante, mais exige une seconde source de vérité à synchroniser avec la restauration du cœur et casse l'usage de `Host.DB()`.
3. **Intégration directe dans le cœur**. Plus court immédiatement, mais contredit l'exigence « ajouter un module ne doit pas modifier le cœur » et rendrait F7 plus difficile.

### Stockage des accès

1. **Connexions globales + liaison many-to-many avec les projets** (choisi, validé avec l'utilisateur). Une connexion sert plusieurs projets ; le mot de passe est saisi une fois. Coût : une table de liaison et une UI de partage.
2. **Connexions portées par chaque projet**. Plus simple à afficher, mais duplique les identifiants et interdit la réutilisation demandée.
3. **Connexions déduites de l'environnement du projet**. Aucun secret chez Jarvis, mais dépend de conventions et ne peut pas être éditée depuis l'UI.

### Import/export

1. **Format JSON portable, pilotes Go uniquement** (choisi). L'export lit schéma et lignes via `database/sql` et écrit une envelope JSON avec types logiques ; l'import traduit ces types en DDL pour le moteur cible. Coût : renonce aux objets spécifiques à chaque moteur et aux très gros volumes (limites explicites en §7.5).
2. **Outils natifs (`mysqldump`, `pg_dump`, `sqlite3`)**. Fidélité maximale, mais impose des binaires à installer et des commandes à construire, contrairement aux contraintes.
3. **Copie de fichiers / dump binaire propre au moteur**. Rapide pour SQLite, mais non portable entre moteurs et difficile à valider.

## 7. Conception

### 7.1 Module et cycle de vie

Nouveau package `core/internal/modules/databases` implémentant `module.Module` avec l'ID `databases`. `Start` crée ses tables avec `CREATE TABLE IF NOT EXISTS` via `Host.DB()` et ne garde pas de handle SQL persistant. `Stop` est sans effet pour l'instant (aucune ressource longue durée). L'enregistrement dans `cmd/jarvis/main.go` passe le slice de modules existant à `core.Open` ; aucune autre ligne du cœur n'est touchée. Le module n'émet pas d'événements sur le bus du cœur.

### 7.2 Données

Deux tables dans la base SQLite partagée, préfixées par l'ID du module :

- `databases_connections` : `id`, `name` (libellé unique), `engine` (`sqlite`|`mysql`|`postgres`), `host`, `port`, `user`, `password`, `database` (base par défaut, optionnelle), `path` (dossier SQLite, voir §7.4), `created_at`, `updated_at`.
- `databases_project_connections` : `project_id`, `connection_id`, clé primaire composée. Une connexion peut être liée à zéro, un ou plusieurs projets.

Le mot de passe est stocké en clair dans le fichier SQLite du data-dir, comme le jeton d'API : c'est un outil local mono-utilisateur. Il ne sort jamais de l'API : les réponses exposent `hasPassword: boolean` à la place. Les champs `user`, `host`, `database` restent visibles. Une connexion supprimée efface ses liaisons ; un projet supprimé peut laisser une liaison orpheline, sans effet : le module filtre ses listes sur les projets existants.

### 7.3 API

Routes sous `/api/modules/databases/`, toutes protégées par le jeton via le montage existant :

- `GET /connections` (option `?projectId=` pour ne lister que les connexions d'un projet), `POST /connections`, `GET /connections/{id}`, `PATCH /connections/{id}`, `DELETE /connections/{id}`.
- `POST /connections/{id}/test` : ouvre la connexion, exécute un ping et renvoie succès/échec sans leaking de mot de passe.
- `GET /connections/{id}/databases` : noms des bases et nombre de tables ; `POST /connections/{id}/databases` avec `{name}` ; `DELETE /connections/{id}/databases/{name}` avec `{confirmName}` dans le corps.
- `GET /connections/{id}/databases/{name}/export` : télécharge le dump JSON ; import en deux temps pour respecter le plafond de requête du cœur (§7.5) : `POST /connections/{id}/databases/{name}/import/upload` reçoit les tranches du fichier avec un identifiant de session, puis `POST /connections/{id}/databases/{name}/import/{sessionId}/apply` reçoit `{mode, targetName?, confirmName?}`.
- `POST /connections/{id}/projects/{projectId}` et `DELETE /connections/{id}/projects/{projectId}` : gérer l'association.

Les noms de bases et de tables issus de l'utilisateur sont validés puis quotés selon le moteur ; ils ne sont jamais interpolés brut. Les identifiants réservés du moteur (`mysql`, `information_schema`, `performance_schema`, `sys`, `postgres`, `template0`, `template1`) ne peuvent pas être supprimés ni écrasés. Chaque connexion et chaque requête a un timeout.

### 7.4 Moteurs et pilotes

`modernc.org/sqlite` pour SQLite, `go-sql-driver/mysql` pour MySQL, `pgx` pour PostgreSQL. Le module isole la construction du `driver.Connector` derrière une petite interface injectable pour permettre les tests sans serveurs réels. Les opérations passent par `database/sql` ; aucune commande shell.

Décisions prises au builder-check (appels du concepteur, pas des choix utilisateur) :

- **SQLite** : `path` désigne un dossier existant, pas un fichier. Chaque base logique est le fichier `<nom>.db` dans ce dossier : `GET .../databases` liste ces fichiers, créer une base crée le fichier, supprimer une base le délie. Le dossier doit déjà exister ; le module ne le crée pas. Cela rend les routes au niveau base cohérentes avec MySQL et PostgreSQL.
- **MySQL/PostgreSQL** : la base par défaut de la connexion est optionnelle. Les opérations serveur (liste, création, suppression de bases) utilisent une connexion d'administration sans base sélectionnée pour MySQL, ou sur la base de maintenance `postgres` pour PostgreSQL. Les opérations sur tables utilisent la base nommée. Le ping de test utilise la cible d'administration si aucune base par défaut n'est définie.

### 7.5 Import/export

Format `jarvis-db-dump-v1` : objet JSON avec `format`, `source` (moteur, base, date), puis `tables` contenant `name`, `columns` (`name`, type logique parmi `int`, `bigint`, `real`, `text`, `blob`, `bool`, `timestamp`, `nullable`, `primaryKey`) et `rows` (tableau de valeurs ; `blob` en base64). L'export écrit table par table dans un fichier temporaire puis le renomme ; l'import lit, valide le format, puis applique dans une transaction par table avec des lots bornés.

Modes d'import : `create` (par défaut) crée `targetName`, qui ne doit pas exister ; `overwrite` exige `confirmName` strictement égal au nom de la base cible, puis supprime et recrée la base avant d'appliquer le dump. L'UI demande la saisie du nom pour ce mode. Les types logiques sont traduits en DDL du moteur cible.

Le cœur plafonne chaque requête à 1 Mo (`api.limitBody`, `core/internal/api/server.go`), sauf `/api/import` qui lui est réservé. Pour respecter l'exigence « cœur inchangé », l'import passe par un envoi par morceaux propre au module (appel du concepteur) : l'UI découpe le fichier en tranches de 512 Ko maximum, `import/upload` les assemble dans un fichier temporaire du data-dir sous un identifiant de session, et `import/{sessionId}/apply` valide puis applique le dump assemblé. Les sessions inachevées sont nettoyées après 24 h. L'utilisateur sélectionne simplement son fichier JSON : le découpage lui est transparent.

Limites : 100 Mo pour le dump assemblé et 10 000 lignes en mémoire par lot ; au-delà, erreur explicite plutôt qu'épuisement mémoire. 512 Ko par tranche HTTP pour rester sous le plafond du cœur.

### 7.6 Sécurité

Jeton Bearer sur toutes les routes ; aucun secret dans les URLs, les réponses ou les logs. Validation stricte des noms, timeout de connexion et de requête, refus des bases système, confirmation obligatoire pour `DROP`/`overwrite`. Le dump ne contient que schéma logique et données : ni utilisateurs, ni privilèges, ni mot de passe. Le mount du module réutilise `h.wrapHandler`, donc les règles d'autorisation du cœur s'appliquent telles quelles.

### 7.7 Sauvegarde et restauration du cœur

Les tables du module font partie du fichier SQLite sauvegardé par `GET /api/export` et restauré par `POST /api/import`. C'est un choix assumé : la configuration des connexions suit la configuration du cœur. Après une restauration, `Host.DB()` renvoie le nouveau handle ; le module doit pouvoir recréer ses tables si le snapshot est plus ancien que lui, sans écraser les données restaurées. Le format de dump F5 reste un fichier séparé, téléchargé à la demande : il n'est pas embarqué dans la sauvegarde du cœur.

### 7.8 Interface

- Une section « Bases de données » dans Réglages pour créer, modifier, tester, supprimer les connexions et gérer leurs associations aux projets.
- Un onglet « Bases de données » dans la page projet (`Tab` étendu, route hash conservée) qui liste les connexions associées, les bases, et propose créer/supprimer/importer/exporter.
- Client API dédié dans `ui/src/`, même convention d'authentification que le reste (en-tête Bearer, aucun secret dans l'URL), texte français, statuts par forme et libellé, tokens CSS uniquement, pas d'ombre ni de dégradé.
- Mot de passe en champ `password` avec bouton d'affichage ; jamais prérempli dans les formulaires d'édition, seulement remplacé si l'utilisateur saisit une nouvelle valeur.
- Import par sélection de fichier JSON ; écrasement derrière une confirmation où l'utilisateur tape le nom de la base. Export par blob avec révocation différée de l'URL.

### 7.9 Tests

- Tests Go du module : SQLite réel en dossier temporaire pour créer/lister/supprimer/importer/exporter ; injection d'un connecteur factice pour vérifier les DDL MySQL/PostgreSQL, les connexions d'administration sans base par défaut et les refus de bases système.
- Tests d'upload par morceaux : assemblage correct, refus d'une tranche supérieure à 512 Ko, nettoyage des sessions expirées.
- Tests de sécurité : mot de passe absent des réponses, `?token=` refusé sur les routes REST du module, `overwrite` sans `confirmName` refusé, noms invalides refusés.
- Tests de cycle de vie : tables recréées après restauration, liaisons de projet supprimées avec la connexion.
- `npm run typecheck` et `npm run build` pour l'UI ; `go test ./...` pour le cœur et le module.

## 8. Laissé au builder

- Nommage exact des colonnes, codes d'erreur et détails des corps de requête, du moment que le contrat de la §7.3 reste cohérent.
- Découpage des fichiers Go du module et des composants React, et découpage du travail en tâches du plan.
- Détail du rendu visuel des écrans, dans les limites du design system existant.
- Détail de la découpe en tranches et du nettoyage des sessions d'import, tant que le plafond de 1 Mo par requête du cœur est respecté.

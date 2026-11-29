# Jarvis — document de conception

Date : 2026-11-29 · Statut : à approuver

## Intention et pourquoi

Un cockpit unique, sur Ubuntu, pour gérer les projets de développement qui tournent en local, au lieu de jongler entre terminaux, dossiers, ports et fichiers de configuration. Usage personnel uniquement. Il regroupe aussi les outils nécessaires pendant le dev et un petit récap pour organiser la journée.

## Objectifs

- Gérer plusieurs projets PHP, Node, Java (et d'autres plus tard), chacun avec son lancement et son port attribué automatiquement.
- Donner à chaque projet un domaine local (ex. `projet.mg`) et du HTTPS, sans configuration manuelle.
- Rendre les projets et le panel accessibles depuis le réseau local (téléphone, autre PC).
- Gérer les bases de données (création, import, export).
- Intégrer un terminal par projet.
- Afficher un récap minimaliste de la journée.
- Rester extensible : les fonctions sont des modules qu'on branche sans toucher au cœur.

## Non-objectifs

- Pas d'éditeur de code intégré : l'appli ouvre l'éditeur habituel.
- Pas d'installation de PHP, Node, JDK, etc. : l'appli utilise ceux déjà présents sur l'Ubuntu.
- Pas de multi-utilisateur, pas de produit à diffuser.
- Pas de mockups à ce stade : on fixe d'abord les fonctionnalités.
- Le tunnel en ligne n'est pas dans le premier périmètre.

## Anti-objectifs (ce qui serait un échec même si ça marche)

- Une configuration manuelle (hosts, certificats, ports) à refaire à chaque projet.
- Un cœur qui exige root en permanence.
- Des projets qui meurent quand on ferme la fenêtre.
- Un récap du jour qui demande de la saisie lourde.

## Contraintes

- Système cible : Ubuntu principalement.
- Les ports 80/443 et le DNS local demandent des privilèges, à limiter au strict nécessaire.
- Le HTTPS local exige l'installation d'une autorité de certification locale sur chaque appareil qui l'utilise (y compris téléphone).
- Les domaines locaux ne se résolvent sur les autres appareils que si un DNS local leur répond.

## Approches envisagées

- **A. Electron tout-en-un** : rapide à démarrer, mais lourd, et le panel n'est pas accessible depuis le réseau sans ajout.
- **B. Tauri + cœur en Rust** : léger, mais le cœur système est plus lent à construire et à faire évoluer.
- **C. Service local + interface web + fenêtre desktop par-dessus** : le panel est naturellement accessible depuis le réseau, les projets survivent à la fermeture de la fenêtre, la coquille est remplaçable.

**Choix validé : C.** Il correspond à la demande d'accès au panel depuis le réseau local, et protège le cœur d'un changement de coquille.

## Décisions prises (validées)

- Architecture C : cœur en **Go** (service en arrière-plan), interface web, fenêtre desktop **Tauri**.
- L'appli utilise les runtimes déjà installés (PHP, Node, JDK...) et n'en installe aucun.
- Pas d'éditeur intégré, pas de multi-utilisateur.

## Décisions prises par moi (à valider à la lecture)

- Proxy, domaines et HTTPS : **Caddy** embarqué comme bibliothèque Go (certificats locaux générés automatiquement).
- DNS local pour les autres appareils : **dnsmasq**, configuré à l'installation, plutôt que d'éditer `/etc/hosts` à chaque projet.
- Ports 80/443 : capacité accordée une seule fois au binaire (`setcap cap_net_bind_service`), pas de root permanent.
- Le cœur tourne sous l'utilisateur normal ; installation du certificat local une seule fois.
- Récap du jour : surtout automatique (projets lancés, temps passé, dernière branche git), avec 3 ou 4 tâches courtes, sans agenda.

## Fonctions et ordre

**Cœur, usage quotidien**
1. Fiche projet : dossier, type, commande de lancement, port automatique.
2. Démarrer, arrêter, redémarrer avec logs en direct et détection de port pris.
3. Domaine local + HTTPS par projet.
4. Terminal intégré par projet, ouverture du dossier et de l'éditeur.

**Modules ensuite**
5. Bases de données (MySQL, PostgreSQL, SQLite) : création, import, export.
6. Accès réseau local : URL de chaque projet pour d'autres appareils.
7. Récap du jour.
8. Tunnel en ligne, plus tard.

## Laissé au constructeur

- Structure interne du code et des modules.
- Format de stockage de la configuration des projets.
- Détails de l'interface (aucun mockup demandé pour l'instant).
- Mécanisme exact de branchement des modules.

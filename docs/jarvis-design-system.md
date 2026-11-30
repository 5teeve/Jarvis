# Jarvis — Design system

Version 1.0 · 30 novembre 2026 · Statut : validé

## Intention

Design system sobre, lisible et professionnel, pensé pour un **cockpit de développeur** utilisé plusieurs heures par jour.

Objectifs :
- Hiérarchie visuelle claire
- États de projet lisibles en un coup d’œil
- Mode sombre confortable (recommandé comme mode principal)
- Personnalité discrète sans austérité excessive
- Cohérence totale via des tokens

## Principes directeurs

1. **Lisibilité d’abord** — contraste élevé, typo lisible, zones cliquables confortables.
2. **Densité maîtrisée** — beaucoup d’information (projets, logs, terminal) sans sensation d’étouffement.
3. **États immédiatement compréhensibles** — on ne doit jamais chercher si un projet tourne ou non.
4. **Sobriété active** — peu de couleurs, mais celles qui existent ont un rôle précis.
5. **Cohérence totale** — tout passe par des tokens. Aucune valeur magique.
6. **Confort long** — mode sombre pensé pour un usage prolongé, mode clair disponible.

## Palette

Base neutre dominante + une seule couleur d’accent + couleurs sémantiques très contenues.

| Token | Usage | Clair | Sombre |
|-------|-------|-------|--------|
| `bg-base` | Fond principal | `#FAFAFA` | `#0C0C0C` |
| `bg-surface` | Panneaux, cartes, header | `#FFFFFF` | `#161616` |
| `bg-elevated` | Modales, menus, terminaux | `#FFFFFF` | `#1C1C1C` |
| `border` | Séparateurs, contours | `#E4E4E4` | `#2A2A2A` |
| `border-strong` | Focus, sélection | `#C8C8C8` | `#3F3F3F` |
| `text-primary` | Texte principal | `#111111` | `#F0F0F0` |
| `text-secondary` | Métadonnées, labels | `#5C5C5C` | `#A0A0A0` |
| `text-muted` | Texte tertiaire | `#8A8A8A` | `#6B6B6B` |
| `accent` | Action principale, focus, liens | `#2563EB` | `#3B82F6` |
| `accent-subtle` | Fond hover / sélection légère | `#EFF6FF` | `#1E3A5F` |
| `success` | Projet en cours | `#16A34A` | `#22C55E` |
| `warning` | Démarrage / attention | `#D97706` | `#F59E0B` |
| `danger` | Erreur / arrêt critique | `#DC2626` | `#EF4444` |

**Règle** : les couleurs sémantiques (`success`, `warning`, `danger`) ne servent **que** aux états et aux actions destructives. Elles ne décorent jamais.

## États de projet

Combinaison **forme + couleur + libellé** pour une lecture rapide et accessible.

| État | Indicateur | Couleur | Libellé |
|------|------------|---------|---------|
| En cours | ● pastille pleine | `success` | En cours |
| Arrêté | ○ pastille vide | `text-muted` | Arrêté |
| Démarrage | ◐ pastille mi-pleine (légère animation) | `warning` | Démarrage |
| Erreur | ▲ triangle | `danger` | Erreur |

Le libellé reste obligatoire (accessibilité et clarté).

## Typographie

| Usage | Police | Taille / interligne | Graisse |
|-------|--------|---------------------|---------|
| Interface | **IBM Plex Sans** | 13/20 (corps), 15/22 (section), 18/26 (titre de page) | 400 / 500 / 600 |
| Code, logs, terminal, URLs, domaines | **IBM Plex Mono** | 12.5/18 ou 13/20 | 400 / 500 |

- Une seule famille sans-serif + une mono.
- Pas de taille inférieure à 12.5 px pour le mono (lisibilité des logs).
- Majuscule initiale uniquement.
- Verbes d’action clairs et cohérents (« Démarrer », « Arrêter », « Ouvrir le terminal »).

## Espacement et forme

- **Échelle d’espacement** : 4 px (4, 8, 12, 16, 24, 32, 48)
- **Rayons** :
  - 4 px → boutons, inputs, badges
  - 6 px → cartes, panneaux
  - 8 px → modales
- **Ombres** : très légères, uniquement sur les surfaces élevées (modales, menus)
  - Clair : `0 1px 2px rgba(0,0,0,0.06)`
  - Sombre : `0 1px 3px rgba(0,0,0,0.4)`
- **Bordures** : 1 px par défaut ; 2 px pour le focus

## Composants clés

### Button

| Variante | Apparence |
|----------|-----------|
| Primary | Fond `accent`, texte blanc |
| Secondary | Contour + texte |
| Ghost | Texte seulement |
| Danger | Fond ou contour `danger` |

Tailles : `sm` (28 px de haut) et `md` (36 px de haut).

### StatusBadge

- Toujours forme + couleur + texte
- Taille compacte, lisible dans une liste dense

### Project row / carte

- Ligne principale : nom + badge d’état + actions rapides (Démarrer / Arrêter)
- Ligne secondaire : domaine, port, type, dossier (en `text-secondary` / mono)

### Terminal et logs

- Fond `bg-elevated`
- Texte mono, contraste élevé
- Distinction discrète stdout / stderr (gris vs `danger` très léger)

### Focus et accessibilité

- Anneau de focus visible (`accent` ou `border-strong`)
- Zones cliquables ≥ 32 px
- Contraste AA minimum (idéalement AAA sur le texte principal)

## Mouvement

- Durée : 120–160 ms
- Courbe : `ease-out`
- Uniquement en réponse à une action utilisateur (ouverture de modal, confirmation, changement d’état)
- Respect strict de `prefers-reduced-motion`
- Seule animation passive autorisée : la pastille de démarrage (très discrète)

## Ton et contenu UI

- Français correct, direct, sans fioriture
- Verbes d’action cohérents partout
- Messages d’erreur utiles (pas seulement « Erreur »)
- Ni trop amical, ni trop robotique

## Écarts par rapport à l’ancienne version

| Aspect | Ancienne version | Version actuelle |
|--------|------------------|------------------|
| Couleurs | Noir / blanc uniquement | Neutres + 1 accent + 3 sémantiques |
| États | Forme seule | Forme + couleur + libellé |
| Ombres | Aucune | Très légères sur surfaces élevées |
| Mode sombre | Présent | Pensé comme mode principal |
| Personnalité | Très austère | Sobre mais plus scannable et confortable |

## Notes d’implémentation

- Tous les styles passent par des tokens CSS (variables).
- Aucune valeur de couleur, d’espacement ou de rayon codée en dur dans les composants.
- Tailwind + variables CSS recommandés.
- Radix UI pour les primitives accessibles (dialog, tabs, etc.).

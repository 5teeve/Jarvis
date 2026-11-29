#!/usr/bin/env bash
# Installe l'autorité de certification locale de Jarvis dans le magasin système.
# À relancer après une régénération de la CA.
set -euo pipefail

DATA_DIR="${JARVIS_DATA_DIR:-$HOME/.local/share/jarvis}"
CA="$DATA_DIR/caddy/pki/authorities/local/root.crt"
DEST="/usr/local/share/ca-certificates/jarvis-local-ca.crt"

if [[ ! -f "$CA" ]]; then
  echo "Certificat introuvable : $CA" >&2
  echo "Démarrez le cœur et un projet, puis relancez ce script." >&2
  exit 1
fi

sudo install -m 0644 "$CA" "$DEST"
sudo update-ca-certificates

cat <<EOF

Autorité locale installée pour Chrome, curl et le système.
Firefox utilise son propre magasin : Réglages → Vie privée et sécurité →
Certificats → Afficher les certificats → Autorités → Importer, puis choisir :
  $CA
Cochez « Confirmer cette autorité pour identifier des sites web ».

Autres appareils : importez le même fichier dans leur magasin de certificats.
La résolution DNS des domaines .mg reste locale à cette machine (F6).
EOF

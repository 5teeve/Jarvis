#!/usr/bin/env bash
# Installe le fragment dnsmasq généré par Jarvis.
# F3 reste local : les autres appareils et l'écoute réseau arrivent avec F6.
set -euo pipefail

DATA_DIR="${JARVIS_DATA_DIR:-$HOME/.local/share/jarvis}"
SRC="$DATA_DIR/dnsmasq/jarvis.conf"
DEST="/etc/dnsmasq.d/jarvis.conf"

if [[ ! -f "$SRC" ]]; then
  echo "Configuration introuvable : $SRC" >&2
  echo "Démarrez le cœur au moins une fois, puis relancez ce script." >&2
  exit 1
fi

if ! command -v dnsmasq >/dev/null 2>&1; then
  echo "dnsmasq n'est pas installé : sudo apt install dnsmasq" >&2
  exit 1
fi

sudo install -m 0644 "$SRC" "$DEST"
sudo systemctl enable --now dnsmasq
sudo systemctl restart dnsmasq

cat <<EOF

Fragment installé : $DEST
Vérification :
  dig +short mon-projet.mg @127.0.0.1

Si systemd-resolved occupe le port 53, dnsmasq ne peut pas démarrer.
Dans ce cas, configurez systemd-resolved pour utiliser 127.0.0.1, ou ajoutez
les domaines dans /etc/hosts. L'ouverture aux autres appareils est prévue en F6.
EOF

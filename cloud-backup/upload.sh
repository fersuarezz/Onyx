#!/bin/sh
# Sube las copias de Onyx (generadas por el contenedor onyx-backup) a Google Drive.
# - copy: solo sube lo nuevo, nunca borra en local.
# - En Drive se guardan RETENTION días; las más antiguas se borran definitivamente
#   (sin pasar por la papelera, que seguiría ocupando espacio), pero solo si hay una
#   copia local reciente.
# - Avisos al móvil por ntfy (topic en .env), solo si algo va mal: error de subida o copia atrasada.
# Se ejecuta a diario desde cron; si un día falla, al siguiente se pone al día.
set -u
DIR=$(cd "$(dirname "$0")" && pwd)
SRC="$DIR/../backend/backups"
DST=gdrive:onyx-backups
RETENTION=90d
MAX_AGE_DAYS=8
LOG="$DIR/upload.log"
RCLONE="$DIR/rclone --config $DIR/rclone.conf --log-level ERROR"
. "$DIR/.env"

notify() { # $1=prioridad $2=etiqueta $3=título $4=mensaje
  curl -fsS -m 20 -H "Title: $3" -H "Priority: $1" -H "Tags: $2" \
       -d "$4" "https://ntfy.sh/$NTFY_TOPIC" >/dev/null || echo "fallo al notificar"
}

fail() {
  echo "=== $(date -Is) ERROR"
  notify high x "Backup Onyx: ERROR" "Falló la subida a Google Drive. Mira cloud-backup/upload.log"
  exit 1
}

{
  echo "=== $(date -Is) inicio"

  $RCLONE copy "$SRC" "$DST" --include 'onyx-*.tar.gz' || fail

  LATEST=$(ls -t "$SRC"/onyx-*.tar.gz 2>/dev/null | head -1)
  if [ -z "$LATEST" ] || [ -z "$(find "$LATEST" -mtime -"$MAX_AGE_DAYS")" ]; then
    # Sin copias nuevas no se borra nada: las antiguas de Drive pueden ser las únicas que queden.
    echo "=== $(date -Is) AVISO: no hay copia de los últimos $MAX_AGE_DAYS días; no se borra nada de Drive"
    notify high warning "Backup Onyx: copia atrasada" "La última copia local es $(basename "${LATEST:-ninguna}"). ¿Está funcionando el contenedor onyx-backup?"
  else
    $RCLONE delete "$DST" --min-age "$RETENTION" --include 'onyx-*.tar.gz' --drive-use-trash=false || fail
  fi

  echo "=== $(date -Is) OK"
} >>"$LOG" 2>&1

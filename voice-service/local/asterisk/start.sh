#!/bin/sh
# Puts the passwords into the config, which cannot read the environment.
set -e
for f in /local/etc/*.conf; do
  sed -e "s|@VOICE_ADDR@|$VOICE_ADDR|g" -e "s|@VOICE_USER@|$VOICE_USER|g" \
      -e "s|@VOICE_PASSWORD@|$VOICE_PASSWORD|g" -e "s|@SIP_PASSWORD@|$SIP_PASSWORD|g" \
      "$f" > "/etc/asterisk/$(basename "$f")"
done
for d in /var/lib/asterisk/sounds /usr/share/asterisk/sounds; do
  mkdir -p "$d/receptionist" "$d/en/receptionist"
  cp /local/sounds/* "$d/receptionist/"
  cp /local/sounds/* "$d/en/receptionist/"
done
exec asterisk -f -vvv

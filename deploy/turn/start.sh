#!/bin/sh
# Puts the settings into the config, which cannot read the environment.
#   PHONE_TURN_SECRET  the same as the JobShout API's, 32 characters or more
#   REALM              the server's name, such as turn.example.com
#   LISTEN_IP          this machine's address
#   EXTERNAL_IP        its public address, if LISTEN_IP is not (cloud NAT)
#   TLS_DIR            a folder with fullchain.pem and privkey.pem; without it
#                      there is no TLS
#   DENY               addresses it must never send to: "1.2.3.4 5.6.7.8-5.6.7.20"
set -eu
umask 077
only() { # name, value, allowed characters
  case "$2" in ''|*[!$3]*) echo "$1 is empty or has characters it may not have" >&2; exit 1;; esac
}
only PHONE_TURN_SECRET "${PHONE_TURN_SECRET:-}" 'A-Za-z0-9'
[ "${#PHONE_TURN_SECRET}" -ge 32 ] || { echo "PHONE_TURN_SECRET needs 32 characters or more" >&2; exit 1; }
only REALM "${REALM:-}" 'A-Za-z0-9.-'
only LISTEN_IP "${LISTEN_IP:-}" '0-9.'
external= tls="no-tls\\nno-dtls" deny=
[ -z "${EXTERNAL_IP:-}" ] || { only EXTERNAL_IP "$EXTERNAL_IP" '0-9.'; external="external-ip=$EXTERNAL_IP/$LISTEN_IP"; }
if [ -n "${TLS_DIR:-}" ]; then
  only TLS_DIR "$TLS_DIR" 'A-Za-z0-9/._-'
  for f in fullchain.pem privkey.pem; do [ -r "$TLS_DIR/$f" ] || { echo "cannot read $TLS_DIR/$f" >&2; exit 1; }; done
  tls="cert=$TLS_DIR/fullchain.pem\\npkey=$TLS_DIR/privkey.pem"
fi
for ip in ${DENY:-}; do only DENY "$ip" '0-9.-'; deny="${deny}denied-peer-ip=$ip\\n"; done
out=/tmp/turnserver.conf
awk -v secret="$PHONE_TURN_SECRET" -v realm="$REALM" -v ip="$LISTEN_IP" -v ext="$external" -v tls="$tls" -v deny="$deny" '
  { gsub(/@PHONE_TURN_SECRET@/, secret); gsub(/@REALM@/, realm); gsub(/@LISTEN_IP@/, ip)
    gsub(/@EXTERNAL_IP@/, ext); gsub(/@TLS@/, tls); gsub(/@DENY@/, deny); print }' "$(dirname "$0")/turnserver.conf" > $out
exec turnserver -c $out

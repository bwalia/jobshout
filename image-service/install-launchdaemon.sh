#!/usr/bin/env bash
# Install the image service as a launchd *daemon*, so it starts at boot with
# nobody logged in.
#
# Why not the agent (install-launchd.sh): a LaunchAgent loads only when its user
# logs into the desktop. The workstation is reached over SSH, so after a reboot
# the agent never loaded and image + video generation was down for 12 days
# (25 Nov – 7 Dec 2026). A daemon has no such dependency. It still runs as the
# installing user (UserName), so it uses the same uv/mflux environment, model
# cache, ~/.jobshout/videos and logs as before.
#
# Run once with sudo:   sudo ./install-launchdaemon.sh
#
# Settings (IMAGE_JWT_SECRET, IMAGE_PORT, …) come from the existing LaunchAgent
# plist, so the secret never has to be typed or passed on a command line. To
# supply it fresh instead: sudo IMAGE_JWT_SECRET=… ./install-launchdaemon.sh
#
# The agent plist is then renamed to *.disabled, so a later desktop login does
# not start a second copy that fights the daemon for the port.
set -euo pipefail

if [[ $EUID -ne 0 ]]; then
  echo "Run with sudo: sudo $0" >&2
  exit 1
fi

RUN_USER="${SUDO_USER:-}"
if [[ -z "$RUN_USER" || "$RUN_USER" == "root" ]]; then
  echo "Run via sudo from the account that owns the service, not as root directly." >&2
  exit 1
fi
RUN_HOME="$(dscl . -read "/Users/$RUN_USER" NFSHomeDirectory | awk '{print $2}')"
RUN_GROUP="$(id -gn "$RUN_USER")"

cd "$(dirname "$0")"
SERVICE_DIR="$(pwd)"

LABEL="com.jobshout.image-service"
DAEMON="/Library/LaunchDaemons/$LABEL.plist"
AGENT="$RUN_HOME/Library/LaunchAgents/$LABEL.plist"
LOG_DIR="$RUN_HOME/Library/Logs/jobshout"
PB=/usr/libexec/PlistBuddy

# Read a value from the agent plist's environment (empty when absent).
agent_env() {
  [[ -f "$AGENT" ]] || return 0
  "$PB" -c "Print :EnvironmentVariables:$1" "$AGENT" 2>/dev/null || true
}

SECRET="${IMAGE_JWT_SECRET:-$(agent_env IMAGE_JWT_SECRET)}"
PORT="${IMAGE_PORT:-$(agent_env IMAGE_PORT)}"; PORT="${PORT:-11435}"
DEFAULT_MODEL="${IMAGE_DEFAULT_MODEL:-$(agent_env IMAGE_DEFAULT_MODEL)}"
DEFAULT_MODEL="${DEFAULT_MODEL:-z-image-turbo}"
# Same `-` (not `:-`) rule as install-launchd.sh: an explicit empty value means
# "disable nothing".
if [[ -n "${IMAGE_DISABLED_MODELS+x}" ]]; then
  DISABLED="$IMAGE_DISABLED_MODELS"
elif [[ -f "$AGENT" ]] && "$PB" -c "Print :EnvironmentVariables:IMAGE_DISABLED_MODELS" "$AGENT" >/dev/null 2>&1; then
  DISABLED="$(agent_env IMAGE_DISABLED_MODELS)"
else
  DISABLED="qwen-image,qwen-image-2512"
fi

if [[ -z "$SECRET" ]]; then
  echo "No IMAGE_JWT_SECRET found in $AGENT or the environment." >&2
  echo "Refusing to install a service that would accept every request." >&2
  exit 1
fi

sudo -u "$RUN_USER" mkdir -p "$LOG_DIR"

# Written 0600 root:wheel: it holds the gateway secret, and launchd refuses
# daemon plists that anyone but root can write.
umask 077
cat > "$DAEMON" <<PLIST_EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
    <key>Label</key>
    <string>$LABEL</string>
    <key>UserName</key>
    <string>$RUN_USER</string>
    <key>GroupName</key>
    <string>$RUN_GROUP</string>
    <key>ProgramArguments</key>
    <array>
        <string>$SERVICE_DIR/run.sh</string>
    </array>
    <key>EnvironmentVariables</key>
    <dict>
        <key>IMAGE_JWT_SECRET</key>
        <string>$SECRET</string>
        <key>IMAGE_PORT</key>
        <string>$PORT</string>
        <key>IMAGE_DEFAULT_MODEL</key>
        <string>$DEFAULT_MODEL</string>
        <key>IMAGE_DISABLED_MODELS</key>
        <string>$DISABLED</string>
        <key>HOME</key>
        <string>$RUN_HOME</string>
        <key>USER</key>
        <string>$RUN_USER</string>
        <key>PATH</key>
        <string>$RUN_HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin</string>
    </dict>
    <key>RunAtLoad</key>
    <true/>
    <key>KeepAlive</key>
    <true/>
    <key>ThrottleInterval</key>
    <integer>30</integer>
    <key>ProcessType</key>
    <string>Interactive</string>
    <key>StandardOutPath</key>
    <string>$LOG_DIR/image-service.log</string>
    <key>StandardErrorPath</key>
    <string>$LOG_DIR/image-service.err.log</string>
    <key>WorkingDirectory</key>
    <string>$SERVICE_DIR</string>
</dict>
</plist>
PLIST_EOF
chown root:wheel "$DAEMON"
chmod 600 "$DAEMON"
plutil -lint "$DAEMON" >/dev/null

# Retire the agent: unload it if a desktop session has it, and rename the plist
# so the next login does not load it again.
RUN_UID="$(id -u "$RUN_USER")"
launchctl bootout "gui/$RUN_UID/$LABEL" 2>/dev/null || true
if [[ -f "$AGENT" ]]; then
  mv "$AGENT" "$AGENT.disabled"
  echo "Agent plist renamed to $AGENT.disabled"
fi

# Stop a copy started by hand (nohup ./run.sh) so the daemon can take the port.
# Interrupted video renders are re-queued by the service on its next start.
PIDS="$(lsof -nP -t -iTCP:"$PORT" -sTCP:LISTEN 2>/dev/null || true)"
if [[ -n "$PIDS" ]]; then
  echo "Stopping the process already on port $PORT: $PIDS"
  kill $PIDS 2>/dev/null || true
  for _ in $(seq 1 100); do
    lsof -nP -t -iTCP:"$PORT" -sTCP:LISTEN >/dev/null 2>&1 || break
    sleep 0.1
  done
fi

# bootout, wait for the label to leave the domain, then bootstrap (see the
# comment in install-launchd.sh for why the wait matters).
launchctl bootout "system/$LABEL" 2>/dev/null || true
for _ in $(seq 1 50); do
  launchctl print "system/$LABEL" >/dev/null 2>&1 || break
  sleep 0.1
done
launchctl bootstrap system "$DAEMON"

printf "Waiting for the service"
for _ in $(seq 1 60); do
  if [[ "$(curl -s -m 3 -o /dev/null -w '%{http_code}' "localhost:$PORT/health")" == "200" ]]; then
    echo " — up."
    echo "Installed $LABEL as a daemon (runs as $RUN_USER, starts at boot)"
    echo "  logs:   $LOG_DIR/image-service.log"
    echo "  status: sudo launchctl print system/$LABEL | head -20"
    echo "  stop:   sudo launchctl bootout system/$LABEL"
    exit 0
  fi
  printf "."
  sleep 2
done
echo
echo "The daemon did not answer /health within 2 minutes. Check:" >&2
echo "  tail -50 $LOG_DIR/image-service.err.log" >&2
echo "  sudo launchctl print system/$LABEL | head -30" >&2
exit 1

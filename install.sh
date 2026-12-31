#!/usr/bin/env bash
#
# Installs Bromeliad as a systemd service on an FRC coprocessor.
# Run from a directory containing the release binaries: sudo ./install.sh

set -euo pipefail

SERVICE_NAME="bromeliad"
BINARY_NAME="bromeliad"
INSTALL_DIR="/usr/local/bin"
UNIT_FILE="/etc/systemd/system/${SERVICE_NAME}.service"
DEFAULT_RECORDING_PATH="/var/lib/bromeliad/recordings"

die() {
    echo "Error: $*" >&2
    exit 1
}

[ "${EUID}" -eq 0 ] || die "run as root (sudo ./install.sh)"
command -v systemctl >/dev/null 2>&1 || die "systemd is required"

echo "--- Installing ${SERVICE_NAME} ---"

# Every recording is an ffmpeg process, so a missing ffmpeg makes the service
# useless. Catch it here rather than at the first match.
if ! command -v ffmpeg >/dev/null 2>&1; then
    echo "ffmpeg is not installed."
    if command -v apt-get >/dev/null 2>&1; then
        read -r -p "Install it now with apt-get? [Y/n]: " REPLY
        if [[ ! "${REPLY:-Y}" =~ ^[Nn] ]]; then
            apt-get update && apt-get install -y ffmpeg
        fi
    fi
    command -v ffmpeg >/dev/null 2>&1 || die "ffmpeg is required; install it and re-run"
fi

ARCH="$(uname -m)"
case "${ARCH}" in
    aarch64|arm64)
        echo "Detected ARM64 (Raspberry Pi / Orange Pi)"
        SOURCE_BIN="./bromeliad-linux-arm64"
        ;;
    x86_64|amd64)
        echo "Detected x86_64"
        SOURCE_BIN="./bromeliad-linux-amd64"
        ;;
    *)
        die "unsupported architecture: ${ARCH}"
        ;;
esac

[ -f "${SOURCE_BIN}" ] || die "${SOURCE_BIN} not found; copy the release binaries into this directory"

# Read configuration before touching the running service, so a mistyped answer
# does not leave the robot with the service stopped.
echo
echo "--- Configuration ---"

EXISTING_TEAM=""
EXISTING_PATH=""
if [ -f "${UNIT_FILE}" ]; then
    EXISTING_TEAM="$(sed -n 's/^Environment="TEAM_NUMBER=\(.*\)"$/\1/p' "${UNIT_FILE}" || true)"
    EXISTING_PATH="$(sed -n 's/^Environment="RECORDING_PATH=\(.*\)"$/\1/p' "${UNIT_FILE}" || true)"
fi

read -r -p "Team number [${EXISTING_TEAM:-simulation}]: " INPUT_TEAM
TEAM="${INPUT_TEAM:-${EXISTING_TEAM}}"
if [ -n "${TEAM}" ] && ! [[ "${TEAM}" =~ ^[0-9]+$ ]]; then
    die "team number must be digits, got '${TEAM}'"
fi
if [ -z "${TEAM}" ]; then
    echo " > Simulation mode (127.0.0.1)"
else
    echo " > Team ${TEAM}"
fi

read -r -p "Recording path [${EXISTING_PATH:-${DEFAULT_RECORDING_PATH}}]: " INPUT_PATH
RECORDING_PATH="${INPUT_PATH:-${EXISTING_PATH:-${DEFAULT_RECORDING_PATH}}}"
mkdir -p "${RECORDING_PATH}"
echo " > Recording to ${RECORDING_PATH}"

read -r -p "Keep free space on disk [2GB]: " INPUT_MIN_FREE
MIN_FREE="${INPUT_MIN_FREE:-2GB}"

read -r -p "Recorder API port [5805]: " INPUT_HTTP_PORT
HTTP_PORT="${INPUT_HTTP_PORT:-5805}"
if ! [[ "${HTTP_PORT}" =~ ^[0-9]+$ ]]; then
    die "HTTP port must be digits, got '${HTTP_PORT}'"
fi
echo " > Recorder API on port ${HTTP_PORT}"

echo
echo "Installing binary to ${INSTALL_DIR}/${BINARY_NAME}..."
if systemctl is-active --quiet "${SERVICE_NAME}"; then
    echo "Stopping the running service..."
    # Give it time to finalize any recording in progress rather than leaving a
    # file that needs repairing on the next boot.
    systemctl stop "${SERVICE_NAME}"
fi

install -m 0755 "${SOURCE_BIN}" "${INSTALL_DIR}/${BINARY_NAME}"

# Ensure dedicated unprivileged system user exists
if ! id -u bromeliad >/dev/null 2>&1; then
    useradd -r -s /usr/sbin/nologin -d /var/lib/bromeliad bromeliad 2>/dev/null || true
fi
chown -R bromeliad:bromeliad "${RECORDING_PATH}" 2>/dev/null || true

EXEC_ARGS="-path ${RECORDING_PATH} -http :${HTTP_PORT}"
if [ -n "${TEAM}" ]; then
    EXEC_ARGS="${EXEC_ARGS} -team ${TEAM}"
fi

echo "Writing ${UNIT_FILE}..."
{
    cat <<EOF
[Unit]
Description=Bromeliad FRC match recorder
Documentation=https://github.com/FRC-2064/Bromeliad
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=${INSTALL_DIR}/${BINARY_NAME} ${EXEC_ARGS}
Restart=always
RestartSec=5

# SIGTERM is the graceful stop: the service interrupts ffmpeg so each recording
# gets its trailer written, then finalizes the session folder.
KillSignal=SIGTERM
KillMode=mixed
TimeoutStopSec=45

User=bromeliad
Group=bromeliad
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=full
ProtectHome=true
ProtectKernelTunables=true
ProtectControlGroups=true
RestrictSUIDSGID=true
ReadWritePaths=${RECORDING_PATH}

StandardOutput=journal
StandardError=journal
SyslogIdentifier=${SERVICE_NAME}
EOF

    cat <<EOF

[Install]
WantedBy=multi-user.target
EOF
} >"${UNIT_FILE}"

echo "Reloading systemd..."
systemctl daemon-reload
systemctl enable "${SERVICE_NAME}"
systemctl restart "${SERVICE_NAME}"

echo
echo "--- Installed. Status: ---"
systemctl status "${SERVICE_NAME}" --no-pager || true
echo
echo "Follow the log with:  journalctl -u ${SERVICE_NAME} -f"
echo "Recordings land in:   ${RECORDING_PATH}"
echo "Kapok recorder URL:  http://$(hostname).local:${HTTP_PORT}"

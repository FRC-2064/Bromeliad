#!/bin/bash

SERVICE_NAME="bromeliad"
INSTALL_DIR="/usr/local/bin"
BINARY_NAME="bromeliad"

if [ "$EUID" -ne 0 ]; then
  echo "Please run as root (sudo ./install.sh)"
  exit
fi

echo "--- Installing/Updating $SERVICE_NAME ---"

ARCH=$(uname -m)
SOURCE_BIN=""

if [[ "$ARCH" == "aarch64" || "$ARCH" == "arm64" ]]; then
    echo "Detected ARM64 (Raspberry Pi)"
    SOURCE_BIN="./bromeliad-linux-arm64"
elif [[ "$ARCH" == "x86_64" ]]; then
    echo "Detected x86_64 (Standard Linux)"
    SOURCE_BIN="./bromeliad-linux-amd64"
else
    echo "Error: Unsupported architecture: $ARCH"
    exit 1
fi

if [ ! -f "$SOURCE_BIN" ]; then
    echo "Error: Could not find $SOURCE_BIN in the current directory."
    echo "Ensure you have copied the binaries to this folder."
    exit 1
fi

if systemctl is-active --quiet $SERVICE_NAME; then
    echo "Stopping existing service to apply updates..."
    systemctl stop $SERVICE_NAME
fi

echo "Installing binary to $INSTALL_DIR/$BINARY_NAME..."
cp "$SOURCE_BIN" "$INSTALL_DIR/$BINARY_NAME"
chmod +x "$INSTALL_DIR/$BINARY_NAME"

echo "--- Configuration ---"

read -p "Enter Team Number (Leave empty for Sim/127.0.0.1): " INPUT_TEAM
if [ -z "$INPUT_TEAM" ]; then
    echo " > Using Simulation Mode (127.0.0.1)"
    ENV_TEAM=""
else
    echo " > Team Number set to: $INPUT_TEAM"
    ENV_TEAM="Environment=\"TEAM_NUMBER=$INPUT_TEAM\""
fi

read -p "Enter Recording Path (Default: ./recordings): " INPUT_PATH
if [ -z "$INPUT_PATH" ]; then
    ENV_PATH=""
    echo " > Using application default path"
else
    mkdir -p "$INPUT_PATH"
    echo " > Recording Path set to: $INPUT_PATH"
    ENV_PATH="Environment=\"RECORDING_PATH=$INPUT_PATH\""
fi

echo "Updating service configuration..."

cat <<EOF > /etc/systemd/system/$SERVICE_NAME.service
[Unit]
Description=Bromeliad Service
After=network.target

[Service]
Restart=always
RestartSec=5
ExecStart=$INSTALL_DIR/$BINARY_NAME
StandardOutput=journal
StandardError=journal
User=root

$ENV_TEAM
$ENV_PATH

[Install]
WantedBy=multi-user.target
EOF

echo "Reloading systemd daemon..."
systemctl daemon-reload
echo "Enabling and starting $SERVICE_NAME..."
systemctl enable $SERVICE_NAME
systemctl start $SERVICE_NAME

echo "--- Success! Status of $SERVICE_NAME: ---"
systemctl status $SERVICE_NAME --no-pager

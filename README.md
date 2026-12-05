# Bromeliad

Bromeliad is a dedicated Linux recording appliance for FRC robot coprocessors (such as the Orange Pi 5 and RUBIK Pi 3). It discovers CameraServer streams via NetworkTables 4.1, automatically triggers recording during matches or enabled practice sessions, and copies video directly to local storage via FFmpeg.

Video travels directly over the robot LAN from camera servers to local storage—**NetworkTables carries discovery, robot state, and status telemetry, never camera video.**

## Key Features

- **Stream Copy First**: Copies multipart MJPEG directly into Matroska (`.mkv`) using `-c:v copy`. There is no live re-encoding overhead, preserving full sensor quality with minimal coprocessor CPU and thermals.
- **Power-Loss Resilient**: Designed on the reality that robot power is cut with a breaker. Files are segmented with continuous input (300 s soft target), metadata commits are atomic, and unfinalized sessions are tracked with `.inprogress` markers.
- **Truthful Telemetry**: Decouples recording intent from actual capture health. A running process PID is not assumed to be recording; telemetry reports `recording: true` only when a camera demonstrates verified frame and byte progress.
- **Collision-Safe Discovery**: Uses full NetworkTables topic identities and deterministic hash suffixes so cameras with similar names (e.g. `Front Left` vs `Front_Left`) never collide or overwrite each other.
- **Outage Continuity**: Retains and retries capturing cameras during transient NetworkTables disconnects, without admitting unverified new endpoints until connection and control return.

## What Recordings Look Like on Disk

```text
recordings/
  .bromeliad-root.json                 # root identity and schema version
  .lock                                # exclusive advisory lock
  sessions/
    20260314_153207_a1b2c3d4/          # stable chronological session ID
      session.json                     # Schema 2 session summary and match metadata
      .inprogress                      # present while capture or finalization is active
      events/                          # rotated diagnostic journal
      cameras/
        Front_Left_7d2f9a10/           # camera name with collision-prevention hash
          0001/                        # attempt generation
            000001.mkv                 # finalized segment
            000001.segment.json        # segment sidecar (PTS span, frames, bytes)
            ffmpeg.0001.log            # FFmpeg stderr diagnostic log
```

## Coprocessor Setup Guide (Raspberry Pi, Orange Pi, & Linux SBCs)

Bromeliad is designed to run headless as a hardened, power-loss resilient recording appliance on any Linux single-board computer (SBC) or coprocessor (such as Raspberry Pi 4/5, Orange Pi 5, RUBIK Pi 3, Radxa ROCK, or x86 mini-PCs).

### 1. Hardware & Electrical Preparation
- **Power supply**: Power the SBC using a dedicated, regulated 5V power converter (e.g. 5V/4A–5A buck converter wired directly to the PDP/PDH), **never** from the roboRIO's USB ports. Coprocessors will brown out during motor acceleration spikes if power is shared or under-rated.
- **Storage**: While microSD cards are fine for bench testing, an external USB 3.0 SSD or NVMe drive (e.g. on Orange Pi 5 / Pi 5 NVMe base) is strongly recommended for competition to prevent SD flash wear and handle high-bandwidth multi-camera video streams.
- **Robot network**: Connect the board's Ethernet port to the robot network switch (e.g. Brainboxes, Zebra, or radio auxiliary port). Assign a static IP address on your team's subnet (e.g., `10.TE.AM.xx` with netmask `255.255.255.0` and gateway `10.TE.AM.1`).

### 2. OS & System Dependencies
1. Flash a 64-bit Linux distribution (e.g., **Raspberry Pi OS Lite 64-bit**, **Armbian Minimal**, or **Ubuntu Server 24.04 ARM64**). A headless / minimal image is preferred to save CPU and RAM.
2. Boot the board, SSH in, and verify/install `ffmpeg` and `curl`:
   ```bash
   sudo apt update && sudo apt install -y ffmpeg curl
   ```

### 3. Installation

Download the release binary for your SBC architecture (`bromeliad-linux-arm64` for Raspberry Pi / Orange Pi / ARM SBCs, or `bromeliad-linux-amd64` for x86 mini-PCs) along with `install.sh`:

```bash
# On your coprocessor:
curl -LO https://github.com/FRC-2064/Bromeliad/releases/latest/download/bromeliad-linux-arm64
curl -LO https://github.com/FRC-2064/Bromeliad/releases/latest/download/install.sh
chmod +x install.sh
sudo ./install.sh
```

The installer:
1. Verifies that `ffmpeg` and systemd are available.
2. Prompts for your **Team Number** (automatically configuring NetworkTables to derive `10.TE.AM.2` for your roboRIO).
3. Prompts for your **Recording Path** (defaults to `/var/lib/bromeliad/recordings`, or point it to your mounted external drive such as `/mnt/ssd/recordings`).
4. Creates an unprivileged dedicated system user (`bromeliad`) with locked-down directory permissions.
5. Installs the binary to `/usr/local/bin/bromeliad`.
6. Writes and starts a hardened systemd service (`/etc/systemd/system/bromeliad.service`).

### 4. Verification & Testing

- **Check service status**:
  ```bash
  systemctl status bromeliad
  ```
- **Follow live service logs**:
  ```bash
  journalctl -u bromeliad -f
  ```
- **Run dry-run configuration self-check**:
  ```bash
  bromeliad -check -team 2064
  ```
- **Monitor NetworkTables telemetry**: Open WPILib **Glass** or **OutlineViewer** on your Driver Station laptop, inspect `/Bromeliad/default/Status`, and verify camera discovery, connection state, and storage capacity.

### 5. Retrieving Match Footage in the Pit

To offload recordings between matches, pull them over the robot network using `scp` or `rsync` from your pit laptop:

```bash
# Replace 'pi' and '10.TE.AM.xx' with your coprocessor user and IP
scp -r pi@10.TE.AM.xx:/var/lib/bromeliad/recordings ./match_footage/
```

## Configuration

Bromeliad supports canonical JSON configuration files, command-line flags, and environment variables. Command-line flags override configuration file settings.

See [`bromeliad.example.json`](bromeliad.example.json) for a complete configuration example.

### CLI Flags

| Flag | Default | Description |
| --- | --- | --- |
| `-config PATH` | `""` | Path to canonical JSON configuration file. |
| `-team INT` | `0` | FRC team number; automatically derives `10.TE.AM.2`. |
| `-server ADDR` | `127.0.0.1` | NetworkTables server address (overrides `-team`). |
| `-port INT` | `5810` | NetworkTables server port. |
| `-path PATH` | `./recordings` | Directory where session folders are written. |
| `-mode MODE` | `auto` | Operating mode: `auto` (follows trigger), `force` (continuous), `off`. |
| `-check` | `false` | Validates configuration and system dependencies, then exits. |
| `-version` | `false` | Prints version information and exits. |

## When It Records

In `auto` mode, recording follows the Driver Station control word (`/FMSInfo/FMSControlData`) according to the configured trigger:

- **`fms-attached-or-enabled`** (default): Records whenever FMS is attached (the match window) OR whenever the robot is enabled (practice field or shop testing).
- **`fms-attached`**: Records only when connected to the official FMS field.
- **`enabled`**: Records only while the robot is actively enabled.

When the trigger clears, recording continues for a **20-second linger window** so that disabled gaps between autonomous and teleoperated periods do not split matches across separate files. Duplicate false signals do not extend the linger deadline.

If NetworkTables drops mid-match, capture continues on already-recording cameras (`continue-existing` policy) rather than cutting the file.

## Status on NetworkTables

Bromeliad publishes a point-in-time diagnostic snapshot as Schema 2 JSON under:

```text
/Bromeliad/<instance_name>/Status
```

Fields include:
- `recording`: `true` only if at least one camera is actively writing progressing frames.
- `session_state`: `idle`, `opening`, `active`, `closing`, `blocked`, or `closed`.
- `current_session_id`: Unique identifier of the current recording folder.
- `active_cameras`: Count of currently supervised camera streams.
- `disk`: Mount status, available bytes, total bytes, and reserve sufficiency.
- `cameras`: Per-camera state, health, selected URL, attempt ID, total segments, and bytes.
- `metadata`: Event name, match number, replay number, match type, station, and alliance.

## Supporting Documentation

- [Hardware and Media Decision Guide](docs/HARDWARE_AND_MEDIA.md): Recommendations for Orange Pi 5 and RUBIK Pi 3, stream copy vs. transcoding, power, thermals, and storage sizing.
- [WPILib Application Input Profile](docs/WPILIB_INPUT_PROFILE.md): Verified topic schemas, control word bitmasks, and CameraServer stream formats for released WPILib 2026.

## Development

```bash
# Run unit and race tests
go test -race ./...

# Static analysis
go vet ./...

# Cross-compile for Linux ARM64 (Orange Pi 5 / RUBIK Pi 3)
GOOS=linux GOARCH=arm64 go build .
```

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

## Installation

Download the release binary for your coprocessor's architecture (`bromeliad-linux-arm64` or `bromeliad-linux-amd64`) along with `install.sh`, and run:

```bash
sudo ./install.sh
```

The installer:
1. Verifies that `ffmpeg` is available on the system.
2. Creates an unprivileged dedicated system user (`bromeliad`).
3. Installs the binary to `/usr/local/bin/bromeliad`.
4. Writes and activates a hardened systemd unit (`/etc/systemd/system/bromeliad.service`).

To follow service logs:

```bash
journalctl -u bromeliad -f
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

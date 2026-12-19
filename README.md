# Bromeliad

Bromeliad is a dedicated Linux recording appliance for FRC robot coprocessors (such as the Orange Pi 5 and RUBIK Pi 3). It discovers CameraServer streams via NetworkTables 4.1, automatically triggers recording during matches or enabled practice sessions, and copies video directly to local storage via FFmpeg.

Video travels directly over the robot LAN from camera servers to local storage—**NetworkTables carries discovery, robot state, and status telemetry, never camera video.**

## Key Features

- **Stream Copy First**: Copies multipart MJPEG directly into Matroska (`.mkv`) using `-c:v copy`. There is no live re-encoding overhead, preserving full sensor quality with minimal coprocessor CPU and thermals.
- **Power-Loss Resilient**: Designed on the reality that robot power is cut with a breaker. Files are segmented with continuous input (300 s soft target), metadata commits are atomic, and unfinalized sessions are tracked with `.inprogress` markers.
- **Truthful Telemetry**: Decouples recording intent from actual capture health. A running process PID is not assumed to be recording; telemetry reports `recording: true` only when a camera demonstrates verified frame and byte progress.
- **Collision-Safe Discovery**: Uses full NetworkTables topic identities and deterministic hash suffixes so cameras with similar names (e.g. `Front Left` vs `Front_Left`) never collide or overwrite each other.
- **Outage Continuity**: Retains and retries capturing cameras during transient NetworkTables disconnects, without admitting unverified new endpoints until connection and control return.
- [Kapok](https://github.com/FRC-2064/Kapok) runs the dashboard and copies finished sessions from the recorder API on port 5805. The robot can record while the pit PC is offline.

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
| `-http ADDR` | `:5805` | Recorder API listen address (use `off` to disable). |
| `-check` | `false` | Validates configuration and system dependencies, then exits. |
| `-version` | `false` | Prints version information and exits. |

## Moving the dashboard to Kapok

If you're updating from a combined build, the old `bromeliad pit` and `bromeliad presenter` commands have moved to `kapok` and `kapok presenter`. The recorder still uses port 5805. The dashboard lives on the pit PC at [127.0.0.1:5806](http://127.0.0.1:5806).

Keep your recording directory and NetworkTables settings when upgrading. Bromeliad accepts the old `http.roborio_*` settings but ignores them. Configure roboRIO log access in Kapok and remove any saved credentials from the robot configuration.

## Getting the video back

Point Kapok at the URL printed by the installer and use **Sync all new** after the session ends. Kapok also gets the robot logs directly from the roboRIO. Check the video and the logs on the PC before clearing anything off the robot.

If you want to check on the recorder directly, use the API. A 404 at `/` is expected. Substitute the coprocessor's address for `bromeliad.local` if needed.

```sh
curl -fsS http://bromeliad.local:5805/api/status
curl -fsS http://bromeliad.local:5805/api/sessions
```

Take a session ID from the list and open `/api/sessions/<id>` for the details or `/api/sessions/<id>/archive.tar` for the whole session. Keep this port on the trusted robot network since it allows changes and deletions.

### If you're working on the connection to Kapok

One easy thing to mix up is the two `mode` fields in `GET /api/status`. The outer one says `coprocessor`. Look at `service.mode` to see if the recorder is in `auto`, `force` or `off`. The [API routes](internal/api/server.go) are a good place to start if the dashboard and recorder disagree.

| Request | What to look for |
| --- | --- |
| `GET /api/info` | Version, instance name, recording directory and whether FFmpeg is available |
| `GET /api/events` | A server-sent event stream starting with a `status` snapshot, followed by status updates and live `log` events |
| `GET /api/sessions/<id>/files/<path>` | A single file from the session. Supports byte ranges so a player can seek through a clip. |
| `GET /api/logs/bromeliad` and `GET /api/logs/service` | Recording logs and the service log respectively |
| `POST /api/mode` | Changes the recording mode. The JSON body for returning to the normal trigger is `{"mode":"auto"}`. |

Downloads leave the originals on the robot. Active sessions and their logs are protected from cleanup. For a batch cleanup request, check both `deleted` and `failed` in the response before assuming every item was removed.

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

## Building from source

Use Go 1.26 or newer and Make. The recorder needs FFmpeg on its path at runtime.

```sh
make build
make test
./bromeliad -config bromeliad.example.json -check
```

`make test` runs Go vet and the race tests. If you're building on a laptop for an ARM64 coprocessor, give the binary the name the installer looks for.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o bromeliad-linux-arm64 .
```

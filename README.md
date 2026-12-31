# Bromeliad

Say we missed a pickup in auto. We can go through the robot logs and see that the intake was running, but that still doesn't tell us if we drove right by the game piece. It would be nice to have the video from that match sitting right next to the logs.

Bromeliad is what we use on Team 2064 to record the cameras on the robot. It gets the camera addresses and the robot state over NetworkTables, then FFmpeg pulls the MJPEG streams directly from CameraServer and saves them as `.mkv` files on the coprocessor. We already have compressed frames coming off the cameras, so we can get away with copying them and doing any conversion we want later in the pit.

Bromeliad runs on the robot. [Kapok](https://github.com/FRC-2064/Kapok) runs on the pit PC and pulls the finished recordings over HTTP. We can shut down the pit PC, take the robot out for a practice match and get the footage when we get back.

If you're updating from a combined build, the old `bromeliad pit` and `bromeliad presenter` commands have moved to `kapok` and `kapok presenter`. The recorder still uses port 5805. The dashboard lives on the pit PC at [127.0.0.1:5806](http://127.0.0.1:5806).

Keep your recording directory and NetworkTables settings when upgrading. Bromeliad accepts the old `http.roborio_*` settings but ignores them. Configure SystemCore log access in Kapok and remove any saved credentials from the robot configuration.

## Installing it on the robot

### Prepare the coprocessor

1. Flash a 64-bit Linux image with systemd. Try Raspberry Pi OS Lite on a Raspberry Pi 4 or 5, or Armbian Minimal on an Orange Pi 5. Check the [board and drive guide](docs/HARDWARE_AND_MEDIA.md) for other options.
2. Use a regulated supply rated for your board and drive. Connect Ethernet to the robot network and give the board a unique address on the team subnet. Write down that address for Kapok.
3. If you use an external SSD, configure it to mount at boot before Bromeliad starts. Check the mount with `findmnt -T /mnt/ssd` (substitute your mount point) so recordings land on the intended drive.
4. Log in over SSH. On Debian-based images, install the tools for recording and checking the API.

```sh
sudo apt update
sudo apt install -y ffmpeg curl
```

### Install and verify the recorder

Use the binary and installer from the same [release](https://github.com/FRC-2064/Bromeliad/releases). For the current source version, build on a development machine from the repository root and copy both files to the board. This example assumes a 64-bit ARM board and SSH access as `pi@bromeliad.local`.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -o bromeliad-linux-arm64 .
scp bromeliad-linux-arm64 install.sh pi@bromeliad.local:
```

Put [install.sh](install.sh) and the matching Linux binary in the same directory on the coprocessor. Use `bromeliad-linux-arm64` for a 64-bit Orange Pi 5 or RUBIK Pi 3 and `bromeliad-linux-amd64` for x86-64. On a systemd machine, run the following from that directory.

```sh
sudo bash install.sh
systemctl is-active bromeliad
journalctl -u bromeliad -f
```

Enter `2064` when it asks for the team. Leaving it blank on a fresh install points NetworkTables at localhost for simulation. Give it a dedicated recording directory. The installer changes ownership of that directory and everything in it to the `bromeliad` service account. It defaults to `/var/lib/bromeliad/recordings`.

The script checks for FFmpeg, installs `/usr/local/bin/bromeliad`, writes [the systemd service](install.sh) and starts it. Check `systemctl cat bromeliad` after an update. The installer rewrites the unit and currently asks how much space to leave free without passing that answer to the recorder. The default reserve is 2 GiB.

Press Ctrl+C to stop following the logs. From the pit PC, [check the status API](#getting-the-video-back) and verify that Kapok can retrieve a completed test recording.

For more control, start with [bromeliad.example.json](bromeliad.example.json). Run this from a checkout with a local build and FFmpeg on your path.

```sh
./bromeliad -config bromeliad.example.json -check
```

That checks the settings and finds FFmpeg. You still need to verify the recording drive and the cameras. To use a JSON file with systemd, include `-config` and its absolute path in the service's `ExecStart`. Command line settings take precedence.

| Recorder flags | What they do |
| --- | --- |
| `-team 2064`, `-server`, `-port` | Team 2064 gives us `10.20.64.2:5810`. An explicit server overrides the team address. |
| `-path` | Set the recording directory. Running the binary by hand defaults to `./recordings`. |
| `-mode` | Use `auto` for normal recording, `force` to record without the match trigger or `off` to stop. |
| `-http` | Listen on `:5805` by default. Use `off` to disable the recorder API, including pit downloads. |
| `-version` | Print the build version and exit. |

## How do I know it's recording?

In `auto` we look at [the control word WPILib publishes](docs/WPILIB_INPUT_PROFILE.md). The default trigger, `fms-attached-or-enabled`, lets us record a match while we're connected to the field and still get footage when we enable the robot in the shop. You can narrow that down to `fms-attached` or `enabled` in the JSON.

When the trigger goes away we keep recording for 20 seconds by default. Disabling and enabling again during that time keeps us in the same session. Losing NetworkTables is a different case. With `continue-existing`, cameras we were already recording can keep going as long as their streams are reachable.

Look at the `service` object in `/api/status` or read the JSON string under `/Bromeliad/<instance_name>/Status` in NetworkTables. The example config uses `robot-coprocessor` for the instance name.

- `desired_recording` tells you whether the recorder is trying to record. If it's false, check `mode`, `control` and `desired_reason`.
- `recording` means at least one camera has shown progress. If we have two cameras, we still need to check both entries in `cameras`. Look for recent progress and increasing byte counts.
- Check `disk` if the session is blocked. Use `session_state`, `current_session_id` and `metadata` to find the right match.

### Finding a match on the drive

A session with one camera looks roughly like this.

```text
recordings/
  .bromeliad-root.json
  .lock
  sessions/
    20260314_153207_a1b2c3d4/
      session.json
      .inprogress
      events/
      cameras/
        Front_Left_7d2f9a10/
          0001/
            000001.mkv
            000001.segment.json
            ffmpeg.0001.log
```

`session.json` summarizes the match. The suffix on the camera folder comes from the full topic name so `Front Left` and `Front_Left` get separate folders. Each recording attempt gets a directory, and FFmpeg splits the video about every five minutes without reopening the stream. Look at the matching `.segment.json` and FFmpeg log if a clip looks odd.

A clean finish removes `.inprogress`. If we lose power, that marker and a `.partial.mkv` may still be there. Keep the original and check what actually plays. The [hardware and media guide](docs/HARDWARE_AND_MEDIA.md) goes through storage estimates, power loss and converting a copy to MP4.

## Getting the video back

Point Kapok at the URL printed by the installer and use **Sync all new** after the session ends. Kapok also gets the robot logs directly from SystemCore. Check the video and the logs on the PC before clearing anything off the robot.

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
| `GET /api/sessions/<id>/files/<path>` | A single file from the session. Supports byte ranges. Kapok sends `X-Kapok-Transfer: 1` for finalized files to request a strong SHA-256 ETag for verified `If-Range` retries. Active and interrupted sessions return 409 for this header. |
| `GET /api/logs/bromeliad` and `GET /api/logs/service` | Recording logs and the service log respectively |
| `POST /api/mode` | Changes the recording mode. The JSON body for returning to the normal trigger is `{"mode":"auto"}`. |

Downloads leave the originals on the robot. Active sessions and their logs are protected from cleanup. For a batch cleanup request, check both `deleted` and `failed` in the response before assuming every item was removed.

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

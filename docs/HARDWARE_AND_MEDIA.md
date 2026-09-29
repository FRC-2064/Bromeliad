# Hardware and media decision

**Recommendation, not a measured board ranking:** start with the **Orange Pi 5, 16 GB**, a board-supported stable **Armbian Minimal Debian 13** image, wired Ethernet, good cooling/power, and tested recording storage. Record existing CameraServer **MJPEG by stream copy to Matroska**. Do **not** add live transcoding just because either SoC advertises media/AI acceleration.

The confirmed **RUBIK Pi 3** is a legitimate second candidate, using its **board-specific Ubuntu Server 24.04 LTS image and matching boot firmware**. If it is already available and reliable, test it before buying another board. A final choice depends more on working drivers, storage/network/power and the actual workload than on this service needing 16 GB of RAM.

## 1. Candidate profiles

| Concern | Orange Pi 5, 16 GB | RUBIK Pi 3 |
|---|---|---|
| Board identification | Exact Orange Pi 5/revision, not implicitly 5 Plus/5B/another RK3588-family board | Confirmed Pi 3; record actual revision/RAM/storage, not just SoC family |
| Proposed OS | Board-specific Armbian stable Minimal CLI, Debian 13/Trixie; choose and record exact kernel/image | Canonical's RUBIK Pi 3 Ubuntu 24.04 Server image plus matching firmware; not generic ARM64 or an RB3 image |
| Initial media acceleration | None required for MJPEG stream copy | None required for MJPEG stream copy; NPU is not a video encoder |
| Deployment dependencies | Go application, tested distro FFmpeg/ffprobe, systemd, working NIC/storage | Same, plus the correct vendor/Canonical boot/driver combination |
| Reasons to prefer | Provisional simpler fit for a conventional headless recorder; owner has specified a 16 GB unit | Existing availability/support familiarity, or a separately justified future Qualcomm/vision workload |
| Unproven | Sustained multi-camera throughput, worst-scene disk rate, thermals, idle power/wakeups, power-loss behavior | Same; advertised accelerator performance is not an FFmpeg encoding result |

An Arch server is possible but not the recommended competition-appliance baseline: rolling updates and board/media-driver maintenance add another release variable. Supporting Arch means testing its exact kernel/userspace profile, not inheriting Debian/Ubuntu results. Do controlled security updates and planned reboot windows; do not update or tune media drivers on match day.

### Physical installation checklist

- Stable regulated robot-compatible supply with adequate transient margin; appropriate wiring/connectors and brownout behavior. Validate the actual power arrangement.
- Sustained cooling under the intended enclosure/ambient temperature; observe throttling rather than assume a heatsink is enough.
- Reliable recording media with measured sustained write behavior and adequate capacity. SSD/NVMe or quality supported external storage may be preferable; verify board interface, enclosure, power and mount behavior. Do not assume every board variant exposes the same connector.
- Wired camera/recorder traffic on the robot LAN where possible. Draw the actual route: recording should not accidentally pull every video stream over the Driver Station radio link. Include roboRIO/camera-server load and field network rules in the test.
- Stable mount identity and no fallback into the boot/root filesystem when a recording drive disappears.
- Headless, dedicated unprivileged service; reliable way to retrieve footage/status in the pit. Storage export/backup remains an operator procedure, not cloud upload in v1.
- Record board/OS/kernel/firmware, FFmpeg build/configuration, storage/filesystem, power/cooling and camera configurations in each validation report. Revalidate changes that affect these assumptions.

## 2. Copy first, encode only for a demonstrated reason

| Approach | Benefits | Costs / prerequisites | Initial disposition |
|---|---|---|---|
| MJPEG → MJPEG/Matroska stream copy | No re-encoding quality loss; low media CPU; works with existing CameraServer advertisements | Potentially large files; not broadly browser/phone-native; timestamps require care | **Recommended initial profile** |
| Camera-native H.264 → container copy | Can reduce both camera-network traffic and disk usage without recorder encoding | Camera must provide it; transport/discovery/keyframes/timestamps need a new tested profile | Future option, not an automatic fallback |
| MJPEG → H.264 on the board | Smaller stored files, potentially easier distribution | Decode + encode cost, heat/power, latency, quality loss, encoder-driver/FFmpeg integration; does NOT reduce incoming MJPEG network traffic | Only after measurements establish a requirement |
| Offline conversion on a workstation | Recording stays simple; choose distribution format/quality later | Extra workflow/storage; not immediately browser-ready on the robot | Recommended when MP4 is needed |

“Hardware supports H.264” is insufficient. Validate the deployed encoder name/API, exact FFmpeg build, kernel/firmware/device access, concurrent camera throughput, memory copies, quality, thermals and recovery. The presence of an NPU is not a reason to choose either board for this recorder. There is no board-specific encoder backend in initial v1.

Matroska/MJPEG is suitable for ffplay/VLC-style playback and some editors, but do not promise native browser or every mobile-player support. Select and test the team's actual retrieval/player workflow. A truncated Matroska file may be partially readable; it is not unconditionally safe or guaranteed seekable.

Example workstation conversion (manual, preserves the source and refuses to overwrite output):

```sh
ffmpeg -n -i INPUT.mkv -map 0:v:0 -an \
  -c:v libx264 -preset medium -crf 20 -pix_fmt yuv420p \
  -movflags +faststart OUTPUT.mp4
```

Availability of libx264 and the input's dimensions/timing must be checked on that workstation. Encoding is a derived export, not repair of missing frames or proof of exact source timing.

## 3. Capacity: measure the camera stream, not just resolution

Useful estimates (before container/log/metadata/filesystem headroom):

```text
bytes ≈ measured average JPEG bytes/frame × observed frames/s × cameras × seconds
GB/hour ≈ total input Mbit/s × 0.45       # decimal GB
```

Illustrative **not measured on either board**: 100 KiB/JPEG × 15 FPS × 2 cameras × 180 seconds is about **527 MiB** of video. Continuous recording at that rate is about **10.3 GiB/hour**. A field-attached window can be much longer than the enabled match; add linger, retries and practice recording. Image complexity/quality can change JPEG sizes greatly at the same resolution/FPS.

Measure typical and worst-scene aggregate bitrate, startup bursts, reserve/stop headroom, filesystem space/inodes, and required matches/days retained. Determine numerical budgets from those measurements; RAM capacity alone says little about storage endurance or network load. Compression on the recorder saves disk but not the incoming network bandwidth. Camera-native bitrate changes affect both, and must be configured explicitly outside Bromeliad rather than silently degrading driver-camera quality.

Proposed segmentation is **300 seconds**, with a separate finite file-size/storage watchdog. Thirty-second segments were considered for smaller repair units, but produce more files/checkpoints; this remains an owner-adjustable D5 tradeoff. A duration target is not an exact byte cap or an exact maximum power-loss window. Prefer continuous-input segment muxing; routine process restarts introduce avoidable gaps.

## 4. Desktop evidence collected during specification work

On the development **Linux AMD64 laptop**, installed FFmpeg **n9.0.2**, a synthetic localhost HTTP multipart source sent repeated **160×120 JPEGs at approximately 12 FPS**. Two roughly three-second recordings used MJPEG stream copy into Matroska with wall-clock input timestamps. Children were bounded and reaped; files/probe JSON and a reproducer were retained outside the repository.

| Case | Child exit | ffprobe counted frames | Reported container duration | File size |
|---|---:|---:|---:|---:|
| Graceful `q` stop | 0 | 37 | 3.04 s | 220,458 bytes |
| SIGKILL | -9 | 35 | absent | 207,905 bytes |

A prior default-input-timestamp experiment reported **1.48 seconds for 37 frames captured over roughly three seconds**. This demonstrates why inferred multipart-MJPEG timestamps must be tested rather than assuming the file duration is right. Wall-clock input timestamps improved this small experiment; they are local arrival timing, not sensor exposure time, and require separate clock-step/jitter/reconnect tests.

**This proves only a small desktop smoke case.** It did not exercise a real CameraServer, the target OS FFmpeg versions, multiple cameras, segment muxing, reconnect options, hardware encoders, full playback/decode validation, filesystem durability, actual power cuts, or either physical board. Graceful `q` is not yet a test of the service's SIGINT/TERM shutdown path. A file readable after SIGKILL is not evidence it survives removal of device power.
The service must allocate exclusively and never overwrite recordings. No application or board performance budget is inferred from this smoke run.

## 5. Remaining board decision gate

Supply or measure:

1. Which physical board is available first, exact OS image/firmware and storage/power/cooling setup.
2. Robot WPILib version/input profile; see [verified source contracts](WPILIB_INPUT_PROFILE.md).
3. Camera count/models, stream protocols, resolution/FPS/quality and worst-scene bitrate. Are all sources CameraServer MJPEG, or do any already provide H.264?
4. Desired recording window, outage behavior, retention duration/capacity and playback/export workflow.
5. Approved limits for control-to-first-frame latency, restart gap, aggregate CPU/RSS, disk/network rate, thermal throttling, idle wakeups and recoverable footage loss.
6. Board access or owner-run test procedure. No private keys/passwords are required in chat.

Run the full application test plan on the selected physical board. If both profiles are advertised as validated, execute both; do not reuse Orange Pi measurements as RUBIK evidence. Reproduce under the intended competing robot/camera/network/disk workload, not just idle synthetic streams.

## Sources checked 2026-09-28

- [Armbian Orange Pi 5 board page](https://armbian.com/boards/orangepi5): board-specific stable Minimal image recommendations/checksum links. Exact images and kernels can change; freeze the image actually installed.
- [Canonical Qualcomm IoT downloads](https://ubuntu.com/download/qualcomm-iot): separate RUBIK Pi 3 Ubuntu 24.04 Server and boot firmware downloads. Do not substitute another Qualcomm board's image.
- [FFmpeg formats](https://ffmpeg.org/ffmpeg-formats.html): Matroska, segment muxer, flushing behavior.
- [FFmpeg protocols](https://ffmpeg.org/ffmpeg-protocols.html): HTTP/reconnect/read-timeout options. Options and semantics are version/build-dependent; validate on each deployed distro build.
- [WPILib source profile](WPILIB_INPUT_PROFILE.md): versioned camera advertisements and control/metadata contracts, separate from the NT4 wire protocol pin.

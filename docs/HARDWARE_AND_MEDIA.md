# Picking a board and a drive for Bromeliad

If we take a 100 KiB JPEG 15 times a second and do that with two cameras, we end up with about 527 MiB in three minutes. That's before we account for the time we're sitting on the field waiting for the match to start. For what we're doing, how fast we can write to the drive and how much space we have on it matter a lot more than whether the board has 16 GB of RAM.

## What we'd start with

The first setup to try is the 16 GB Orange Pi 5 running a stable Armbian Minimal Debian 13 image, wired Ethernet and a dedicated recording drive. If we already have a RUBIK Pi 3, it makes sense to test it before buying another board. We don't have measurements comparing the two on the robot.

| Board | Image to try | What to check |
| --- | --- | --- |
| Orange Pi 5 | [Armbian Minimal for the Orange Pi 5](https://armbian.com/boards/orangepi5) | Check the exact revision, storage connector and kernel. The 5, 5B and 5 Plus have different hardware. |
| RUBIK Pi 3 | [Canonical's Ubuntu Server 24.04 image and matching boot firmware](https://ubuntu.com/download/qualcomm-iot) | Use the RUBIK Pi 3 downloads and check the drivers for the network and recording drive. |

Both need systemd and a working FFmpeg build. Install ffprobe as well so we can inspect the files. If you use Arch, test that kernel and set of packages separately. Record the image, firmware, kernel and FFmpeg version that worked so we can reproduce the setup after an update.

## How much space do we need?

The numbers above are an example. Point the cameras at a moving robot and a busy field and compare the file sizes to what you got looking at a wall in the shop. Even at the same resolution and frame rate the JPEGs can be quite a bit larger.

```text
video bytes ≈ average JPEG bytes × frames per second × cameras × seconds
GB per hour ≈ combined incoming Mbit/s × 0.45
```

That example works out to about 10.3 GiB per hour. If the cameras have different settings, calculate each separately and add them. Include practice, time attached to the field, the 20 second linger, logs, filesystem overhead and the free space reserve. Budget for the longest stretch between trips back to the pit PC.

Bromeliad asks FFmpeg to start a new segment about every 300 seconds. This keeps the stream open between files. Shorter segments give us more files to manage and potentially less footage in the last unfinished file. The target duration doesn't guarantee a maximum file size or how much we can recover after losing power.

## Why keep the MJPEG?

CameraServer is already sending us compressed images. [The recorder](../internal/recorder/args.go) uses `-c:v copy` to put those frames in a Matroska file. Converting that stream to H.264 on the robot would mean decoding and encoding each frame again. It could save disk space, but we'd have already sent the same amount of data over Ethernet.

If network traffic is the issue, measure the camera stream first. A camera that sends H.264 directly could reduce both bandwidth and disk use. We'd need to test discovery, transport, timestamps and keyframes before using it with Bromeliad. The current recording profile assumes MJPEG. Neither board needs an NPU for this, and we'd have to test the actual hardware encoder with our drivers and FFmpeg build before relying on it.

Try the MKV in VLC or ffplay. For a browser or a phone, the pit dashboard can convert a synced clip. To do the same thing by hand on a PC with libx264 available, substitute the filenames below.

```sh
ffmpeg -n -i INPUT.mkv -map 0:v:0 -an \
  -c:v libx264 -preset medium -crf 20 -pix_fmt yuv420p \
  -movflags +faststart OUTPUT.mp4
```

This leaves the MKV alone and refuses to overwrite an existing MP4. Play the export on the device you'll actually use. Re-encoding can't recover missing frames.

## What we've tested so far

An earlier test on a Linux AMD64 laptop used FFmpeg n9.0.2 and a local HTTP server repeating a 160×120 JPEG about 12 times a second. Both runs below used wall-clock input timestamps and lasted roughly three seconds.

| How FFmpeg stopped | Exit | Frames counted by ffprobe | Container duration | File size |
| --- | ---: | ---: | ---: | ---: |
| Pressed `q` | 0 | 37 | 3.04 s | 220,458 bytes |
| SIGKILL | -9 | 35 | Missing | 207,905 bytes |

With the default input timestamps, an earlier run reported 1.48 seconds for 37 frames captured over about three seconds. That's a pretty big difference if we're trying to line up the video with a robot log. Wall-clock timestamps got closer here, but they tell us when the frames arrived. The camera took the pictures earlier.

We could read frames after killing FFmpeg. The laptop and drive still had power, so this doesn't tell us what happens when we turn off the robot. We also haven't established either board's throughput or tested the service's shutdown sequence with that experiment.

## Before putting it on the robot

1. Record the board revision, drive, filesystem, power supply, cooling, enclosure and camera settings. Check that the drive mounts where expected and that a missing drive won't leave us filling the boot disk.
2. Check [what WPILib publishes](WPILIB_INPUT_PROFILE.md) and trace the route from each camera to the recorder. Keep video on the wired robot network. Check the load on the camera servers, roboRIO and network with every camera running.
3. Record a full session under load. Measure the delay to the first frame, CPU and memory use, temperature, throttling, write rate and space left. Compare the clip duration to elapsed time and check playback on the pit PC.
4. On a bench setup with a spare drive, test a dropped stream, a NetworkTables disconnect, a service restart and loss of power separately. Check the gaps, the last playable clip and the next recording. Agree on how much loss the team can live with before using the setup at an event.

For the FFmpeg options, see the [segment muxer and Matroska documentation](https://ffmpeg.org/ffmpeg-formats.html) and [HTTP protocol options](https://ffmpeg.org/ffmpeg-protocols.html). Check them against the build installed on the board.

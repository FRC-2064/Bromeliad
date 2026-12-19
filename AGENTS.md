# Bromeliad recorder

Bromeliad runs on a Linux robot coprocessor. It watches NetworkTables, supervises FFmpeg, writes local sessions and exposes the recorder API on port 5805. Recording must continue when the pit PC is unavailable.

- Keep dashboard UI, event feeds, pit operations, presentation assets, transfer scheduling, transcoding and roboRIO SFTP clients off the robot. Kapok owns pit workflows.
- Keep the API contract in `README.md` and `internal/api` compatible with Kapok. Preserve the status envelope, session and log paths, SSE events and byte-range downloads. Coordinate wire changes with Kapok and add contract tests.
- Keep cleanup explicit. Never remove an active session or its logs, and never delete data as a side effect of a download.
- Preserve the session format, interrupted-session markers, root lock, camera identity and control-state behavior. Consult `docs/WPILIB_INPUT_PROFILE.md` and `docs/HARDWARE_AND_MEDIA.md` before changing recorder behavior.
- Use temporary storage in tests. Do not use real robot addresses, credentials or recordings.
- Run `gofmt` on edited Go files, `make test` and a Linux ARM64 build with `CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build ./...`. Check installer edits with `bash -n install.sh`. Build and test without a frontend toolchain.

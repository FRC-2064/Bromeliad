# WPILib application input profile

Status: source-verified proposal, **not a capture from the owner's robot**. Checked 2026-09-28.

## Why a profile is necessary

The NT4 protocol and the topics a robot application publishes are different contracts. The NT4 rewrite's specification commit (`9bafe28dd408442a16d46921a8783d62a7437900`) is **not** a safe implicit pin for Bromeliad's `/FMSInfo` interpretation: its newer robot sources publish a different `/DriverStation` struct interface.

The initial Bromeliad profile proposed here is **`wpilib-2026-fmsinfo`**, verified against released WPILib **v2026.2.2**, annotated tag object `1fd159938f65ee9d0b22c8a369030b68e0efa82c`, commit **`7ca35e5678cf32caec6a1a866ca51d0136c4c398`**. Confirm the deployed robot's version/profile before enabling automatic recording. Force/static-camera mode does not require a control publisher.

## Source-verified 2026 profile

The robot's WPILib DriverStation implementation publishes these topics; this is not a claim that the field directly publishes to the coprocessor.

| Topic below `/FMSInfo/` | NT type | Validation / interpretation |
|---|---|---|
| `FMSControlData` | `int` | Packed control flags; nonnegative uint32 domain, known current bits below |
| `GameSpecificMessage` | `string` | Opaque text; proposed retained limit 16 KiB |
| `EventName` | `string` | Label text; proposed retained limit 1024 bytes; not a path |
| `MatchNumber` | `int` | 0 means not identified; proposed 0–65535 |
| `ReplayNumber` | `int` | Proposed 0–255 |
| `MatchType` | `int` | 0 none, 1 practice, 2 qualification, 3 elimination; preserve other bounded codes as unknown |
| `StationNumber` | `int` | 1–3; 0/invalid means unknown, never a fourth station |
| `IsRedAlliance` | `boolean` | Preserve presence/quality separately; false means blue only when the source state is applicable |

Initial publisher defaults include control 0, empty event/game text, match/replay/type 0, red alliance true, station 1. A received value is not proof these defaults have been replaced by actual event data. Mark metadata quality and provenance, rather than asserting an alliance from an initialized default while no DS/FMS state is available.

Control masks for this **2026 numeric profile**:

| Meaning | Mask |
|---|---|
| Enabled | `0x01` |
| Autonomous | `0x02` |
| Test | `0x04` |
| Emergency stop | `0x08` |
| FMS attached | `0x10` |
| DS attached | `0x20` |

These follow the released HAL control-word layout copied into the integer publisher by the C++ implementation and Java JNI. Higher bits are retained for diagnosis but do not acquire invented behavior. The proposed trigger uses the raw flags selected in the spec; it is not a claim to implement every WPILib `IsEnabled()` precondition. In particular, WPILib's high-level `IsEnabled()` also checks DS attachment. The owner can select a stricter trigger at the contract gate; tests must use the chosen truth table.

**The Java publisher sets a control word only when it changes.** The C++ sender's entry wrapper also deduplicates unchanged values. A constant control word for five minutes is not evidence of an NT outage or stopped recording intent. Socket liveness also does not prove the DriverStation producer is alive. Do not implement an unspecified periodic-control heartbeat.

The strict profile expects NT integers. If older numeric-double sources are needed, enable an explicitly named/tested numeric-compatibility option, accepting only finite exact integers in range. Do not silently coerce a raw struct, arbitrary arrays, fractional doubles, NaN, infinity, or overflowing integers into flags.

### Camera discovery

Released CameraServer publishes `/CameraPublisher/<source>/streams` as `string[]`, with MJPEG advertisements shaped like:

```text
mjpg:http://10.TE.AM.X:1181/?action=stream
```

The actual port/host are supplied by the publisher, not inferred from this example. The list may include hostnames, USB addresses, other interface addresses, or HTTP-camera passthrough URLs. Parse the known wrapper, validate the underlying URL, and choose a reachable route from the recorder's network. Camera topic identity is distinct from filename sanitization and IP address.

## Newer `/DriverStation` interface: do not auto-fallback

At NT4 reference commit `9bafe28...`, `wpilibc/.../driverstation/internal/DriverStationBackend.cpp` publishes `/DriverStation/ControlWord` as a **struct**, not the older packed NT integer. Names also differ (for example `GameData`). Its HAL Java `ControlWord` representation contains high-position flags in a 64-bit value; copying the old six low-bit masks would be wrong.

The generic go-nt4 value transport can carry raw/custom data, but Bromeliad has not implemented or validated this struct schema. Adding a `wpilib-driverstation-struct` profile requires pinning the complete NT schema/packing, endianness, lengths, field meaning, independent fixtures and actual producer interoperability. Do not infer it merely from a Java implementation bit constant. No topic-name guessing or automatic precedence between two competing control sources.

If the configured source profile is unavailable or wrong-typed, status is **trigger unavailable/unknown** and automatic startup remains off. Show the discovered alternative as a diagnostic, not an implicit command. Confirm the robot's WPILib version as an owner input before B3 freezes its adapter.

## Primary references

Pinned released source:

- [Java DriverStation: MatchDataSender and change-only publication](https://github.com/wpilibsuite/allwpilib/blob/7ca35e5678cf32caec6a1a866ca51d0136c4c398/wpilibj/src/main/java/edu/wpi/first/wpilibj/DriverStation.java)
- [C++ DriverStation: sender types, deduplication, and control-word copy](https://github.com/wpilibsuite/allwpilib/blob/7ca35e5678cf32caec6a1a866ca51d0136c4c398/wpilibc/src/main/native/cpp/DriverStation.cpp)
- [HAL control-word layout](https://github.com/wpilibsuite/allwpilib/blob/7ca35e5678cf32caec6a1a866ca51d0136c4c398/hal/src/main/native/include/hal/DriverStationTypes.h)
- [JNI numeric control-word transfer](https://github.com/wpilibsuite/allwpilib/blob/7ca35e5678cf32caec6a1a866ca51d0136c4c398/hal/src/main/native/cpp/jni/DriverStationJNI.cpp)
- [CameraServer source and stream advertisements](https://github.com/wpilibsuite/allwpilib/blob/7ca35e5678cf32caec6a1a866ca51d0136c4c398/cameraserver/src/main/native/cpp/cameraserver/CameraServer.cpp)

Different/newer reference, **not the same application profile**:

- [DriverStationBackend at NT4 reference commit](https://github.com/wpilibsuite/allwpilib/blob/9bafe28dd408442a16d46921a8783d62a7437900/wpilibc/src/main/native/cpp/driverstation/internal/DriverStationBackend.cpp)
- [HAL Java ControlWord at that commit](https://github.com/wpilibsuite/allwpilib/blob/9bafe28dd408442a16d46921a8783d62a7437900/hal/src/main/java/org/wpilib/hardware/hal/ControlWord.java)

Retrieved released source, tag resolution and SHA-256 manifest are preserved in the planning artifacts under `wpilib-stable/`. Primary source inspection proves these source contracts, not the configuration or behavior of the owner's physical robot.

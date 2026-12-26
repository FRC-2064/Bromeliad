# What Bromeliad reads from WPILib

If we can see the cameras in Kapok but nothing starts recording when we enable the robot, the first thing to look for is `/FMSInfo/FMSControlData`. We can have a perfectly good NetworkTables connection and still be waiting on a topic the robot never publishes.

Bromeliad uses the `wpilib-2026-fmsinfo` profile. The topic names and types below were checked against WPILib v2026.2.2 on September 28, 2026 (tag object `1fd159938f65ee9d0b22c8a369030b68e0efa82c`, commit `7ca35e5678cf32caec6a1a866ca51d0136c4c398`). They come from the WPILib source. Check the topics on the robot we're actually running as well.

## When should we record?

The DriverStation code running on the robot publishes a packed integer. For example, `0x20` means the Driver Station is attached. Enable the robot in teleop and we get `0x21`. The extra `0x01` is what starts a practice recording with our default settings. On the field we can also start with `0x30`, since the FMS is attached even though we're disabled.

| Bit | Meaning |
| --- | --- |
| `0x01` | Enabled |
| `0x02` | Autonomous |
| `0x04` | Test |
| `0x08` | Emergency stop |
| `0x10` | FMS attached |
| `0x20` | Driver Station attached |

[The controller](../internal/controller/controller.go) checks either the enabled bit, the FMS bit or both depending on the trigger. The default accepts either one. WPILib's higher level `IsEnabled()` also checks Driver Station attachment. Keep that distinction in mind when testing with simulated values.

The Java and C++ publishers can skip unchanged values. If we're sitting disabled for five minutes, we can go five minutes without a new control word. Check the connection separately. A quiet topic alone tells us very little.

## What goes into the match information?

These names are all under `/FMSInfo/`. [The parser](../internal/ntinput/fms.go) updates the match information as values arrive. [The adapter](../internal/ntinput/adapter.go) forwards match updates even when the control word stays constant. They leave the control timestamp unchanged. Losing a match field or the camera subscription doesn't invalidate control.

| Topic | NT type | How we use it |
| --- | --- | --- |
| `FMSControlData` | `int` | Unsigned 32-bit range. The flags above determine the trigger. |
| `EventName` | `string` | Event label |
| `MatchNumber` | `int` | 0 through 65535, with 0 meaning unidentified |
| `ReplayNumber` | `int` | 0 through 255 |
| `MatchType` | `int` | 0 for none, 1 for practice, 2 for qualification, 3 for elimination |
| `StationNumber` | `int` | 1 through 3 |
| `IsRedAlliance` | `boolean` | True for red, false for blue |
| `GameSpecificMessage` | `string` | Published by WPILib and ignored by this parser |

WPILib can initialize the alliance to red and the station to 1 with an empty event name and a match number of 0. Seeing red 1 at startup doesn't mean we've been assigned to that station.

The [example config](../bromeliad.example.json) sets `nt.numeric_compatibility` to true. That lets the parser accept whole numbers sent as doubles. Fractional values, infinities and NaN are rejected. With compatibility off, use NT integers.

## Where does the video come from?

CameraServer publishes a `string[]` under `/CameraPublisher/<source>/streams`. For example, one of the entries for a front camera might look like this.

```text
mjpg:http://10.20.64.2:1181/?action=stream
```

Use the address the camera advertises. A camera can list a hostname, a USB address and an Ethernet address all for the same stream. [Discovery](../internal/discovery/discovery.go) strips the MJPEG prefix, checks the URL and favors configured networks and then the team subnet. Loopback and HTTPS need explicit permission in the camera config. Check reachability from the coprocessor since your laptop may have a different route.

## What if we only see `/DriverStation/ControlWord`?

The WPILib sources at the NT4 reference commit `9bafe28dd408442a16d46921a8783d62a7437900` use a struct and different topic names, including `GameData`. Applying the six masks above to that struct would give us the wrong answer. The adapter subscribes to `/FMSInfo` and `/CameraPublisher` and doesn't decode that newer struct. Changing the profile name in JSON won't add support.

Without a valid control value, automatic recording won't start. To check the camera separately, use `force` with a reachable stream, then return to `auto`. Supporting the new interface will require checking its layout and byte order against a real publisher and adding test cases for that schema.

## WPILib sources

### WPILib v2026.2.2

- [Java DriverStation: MatchDataSender and change-only publication](https://github.com/wpilibsuite/allwpilib/blob/7ca35e5678cf32caec6a1a866ca51d0136c4c398/wpilibj/src/main/java/edu/wpi/first/wpilibj/DriverStation.java)
- [C++ DriverStation: sender types, deduplication, and control-word copy](https://github.com/wpilibsuite/allwpilib/blob/7ca35e5678cf32caec6a1a866ca51d0136c4c398/wpilibc/src/main/native/cpp/DriverStation.cpp)
- [HAL control-word layout](https://github.com/wpilibsuite/allwpilib/blob/7ca35e5678cf32caec6a1a866ca51d0136c4c398/hal/src/main/native/include/hal/DriverStationTypes.h)
- [JNI numeric control-word transfer](https://github.com/wpilibsuite/allwpilib/blob/7ca35e5678cf32caec6a1a866ca51d0136c4c398/hal/src/main/native/cpp/jni/DriverStationJNI.cpp)
- [CameraServer source and stream advertisements](https://github.com/wpilibsuite/allwpilib/blob/7ca35e5678cf32caec6a1a866ca51d0136c4c398/cameraserver/src/main/native/cpp/cameraserver/CameraServer.cpp)

### The newer DriverStation interface

- [DriverStationBackend at NT4 reference commit](https://github.com/wpilibsuite/allwpilib/blob/9bafe28dd408442a16d46921a8783d62a7437900/wpilibc/src/main/native/cpp/driverstation/internal/DriverStationBackend.cpp)
- [HAL Java ControlWord at that commit](https://github.com/wpilibsuite/allwpilib/blob/9bafe28dd408442a16d46921a8783d62a7437900/hal/src/main/java/org/wpilib/hardware/hal/ControlWord.java)

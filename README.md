# thermald-ng

Next-Gen CPU Temperature Monitor and Frequency Throttler

This is a systemd service that monitors CPU temperature and adjusts the maximum CPU frequency to prevent overheating. It uses the CPU's native frequency table for granular, hardware-compliant throttling.

## Features

- Monitors CPU temperature against a configurable threshold with hysteresis
- Gradually adjusts maximum CPU frequency to the next available step in the frequency table when temperature exceeds threshold + buffer (throttling down)
- Gradually restores frequency to the next higher step when temperature drops below threshold - buffer (throttling up)
- Damps oscillation with a restore cooldown: after any frequency change the cap may only step back up once the cooldown has elapsed, so throttling reacts immediately but recovery is gradual instead of springing back and re-heating
- Uses the driver's frequency table when available (ARM/Qualcomm, `acpi-cpufreq`); otherwise synthesizes evenly spaced steps between the hardware min/max frequencies (`amd-pstate`, `intel_pstate`)
- Polls at configurable intervals
- Averages all CPU thermal zones for accurate temperature reading, falling back to CPU hwmon sensors (`k10temp`, `coretemp`, ...) on systems whose thermal zones are all generic `acpitz`
- Coexists with other frequency managers (power profile daemons, firmware): external changes to the frequency cap are detected each poll and adopted rather than overwritten
- Configurable via CLI flags or environment variables
- Never throttles below a configurable floor (default: half the maximum frequency), because capping every core at the table's lowest frequencies can make the system unresponsive
- Optional fan boost (`--fan-boost`): when the throttle floor is reached and the CPU is still above threshold + buffer, cooling is raised to maximum, then restored once the temperature drops below threshold - buffer. Fans are forced to full speed via hwmon `pwm*_enable` when the driver accepts writes; on machines whose firmware rejects that (e.g. hp-wmi on some HP models, which exposes the attribute but returns EINVAL), the ACPI platform profile is switched to `performance` instead, engaging the firmware's most aggressive fan curve. Each candidate is probed at startup by writing its current value back, so a dead control is never relied on
- Restores the maximum frequency on shutdown (SIGINT/SIGTERM), so a stopped service never leaves the CPU throttled
- Supports `--dry-run` for testing without root: logs intended frequency changes without writing to sysfs
- Logs set vs. actual frequencies for debugging
- Keeps the journal quiet: frequency changes are logged immediately, but routine temperature lines are rate limited (default one per 5 minutes) and report the temperature range observed since the previous line

## Installation

1. Build the program (and optionally run the tests):

   ```bash
   make build
   make test
   ```

2. Install the service (requires root):

   ```bash
   sudo make install
   ```

   This will install the binary to `/usr/local/bin/`, the systemd service to `/etc/systemd/system/`, and the config file to `/etc/thermald-ng/`.

3. Enable and start the service:

   ```bash
   sudo systemctl daemon-reload
   sudo systemctl enable thermald-ng
   sudo systemctl start thermald-ng
   ```

4. Check status:

   ```bash
   sudo systemctl status thermald-ng
   ```

## NixOS

The repo is a flake exposing a package and a NixOS module. Add it as an input and enable the service:

```nix
{
  inputs.thermald-ng.url = "github:flipfloptech/thermald-ng";

  # In a NixOS module (with `inputs` passed via specialArgs):
  imports = [ inputs.thermald-ng.nixosModules.default ];

  services.thermald-ng = {
    enable = true;
    # autoStart = false;      # install the unit without starting it at boot
    # settings = {            # written to /etc/thermald-ng/config.env
    #   THERMALD_NG_THRESHOLD_TEMP = "85.0";
    # };
  };
}
```

## Uninstallation

To uninstall:

```bash
sudo make uninstall
```

This will remove the binary and service file, and prompt whether to remove the config file.

## Logs

View logs with:

```bash
sudo journalctl -u thermald-ng -f
```

## Configuration

The service can be configured via command-line flags or environment variables. Environment variables can be set in the config file `/etc/thermald-ng/config.env`, which is sourced by the systemd service.

- `thresholdTemp`: Temperature threshold in °C (default 90.0)
  - CLI: `--threshold <float>`
  - Env: `THERMALD_NG_THRESHOLD_TEMP=<float>`
- `buffer`: Hysteresis buffer in °C (default 5.0)
  - CLI: `--buffer <float>`
  - Env: `THERMALD_NG_BUFFER=<float>`
- `pollInterval`: Polling interval (default 5s)
  - CLI: `--poll <duration>`
  - Env: `THERMALD_NG_POLL_INTERVAL=<duration>`
- `cooldown`: Minimum time after a frequency change (in either direction, or an external change) before the cap may step back up (default 60s). Throttling down is never delayed. Set to `0s` to disable and rely on hysteresis alone.
  - CLI: `--cooldown <duration>`
  - Env: `THERMALD_NG_COOLDOWN=<duration>`
- `steps`: Number of frequency steps to synthesize when the driver exports no frequency table (default 10)
  - CLI: `--steps <int>`
  - Env: `THERMALD_NG_STEPS=<int>`
- `logInterval`: Minimum time between routine temperature log lines (default 5m). Each line reports the range observed since the previous one; frequency changes are always logged immediately. Set to `0s` to log every poll.
  - CLI: `--log-interval <duration>`
  - Env: `THERMALD_NG_LOG_INTERVAL=<duration>`
- `minFreq`: Lowest frequency in kHz the throttler may set (default 0 = half the table max). Throttling stops at the lowest table entry at or above this floor.
  - CLI: `--min-freq <int>`
  - Env: `THERMALD_NG_MIN_FREQ=<int>`
- `fanBoost`: Raise cooling to maximum when the throttle floor is reached and the temperature is still above threshold + buffer (default false). Two mechanisms, probed at startup: hwmon `pwm*_enable` controls that accept writes get `0` (full speed); otherwise `/sys/firmware/acpi/platform_profile` is switched to `performance`. The previous value is remembered and restored once the temperature drops below threshold - buffer (on the same cooldown as frequency restores) and on shutdown; a stale boost value is never restored, so a crashed instance cannot leave cooling pinned at maximum. Startup fails when neither mechanism works.
  - CLI: `--fan-boost`
  - Env: `THERMALD_NG_FAN_BOOST=<bool>`
- `--dry-run` (CLI only): log intended frequency changes without writing to sysfs
- `--version` (CLI only): print the version (git revision) and exit. The same version is logged at startup, so `journalctl -u thermald-ng` shows which build is running.

The throttling adjusts the maximum CPU frequency to the next available frequency step in the CPU's frequency table, using the full range from minimum to maximum available frequencies.

Logs include set vs. actual frequencies for debugging.

For systemd, edit `/etc/thermald-ng/config.env` to set environment variables, or use drop-in files:

```bash
sudo systemctl edit thermald-ng
```

Add:

```
[Service]
Environment=THERMALD_NG_THRESHOLD_TEMP=75
Environment=THERMALD_NG_BUFFER=3
```

Or pass arguments in ExecStart (edit the service file):

```
ExecStart=/usr/local/bin/thermald-ng --threshold 75 --buffer 3
```

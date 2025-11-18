# thermald-ng

Next-Gen CPU Temperature Monitor and Frequency Throttler

This is a systemd service that monitors CPU temperature and adjusts the maximum CPU frequency to prevent overheating. It uses the CPU's native frequency table for granular, hardware-compliant throttling.

## Features

- Monitors CPU temperature against a configurable threshold with hysteresis
- Gradually adjusts maximum CPU frequency to the next available step in the frequency table when temperature exceeds threshold + buffer (throttling down)
- Gradually restores frequency to the next higher step when temperature drops below threshold - buffer (throttling up)
- Polls at configurable intervals
- Averages all CPU thermal zones for accurate temperature reading
- Configurable via CLI flags or environment variables
- Logs set vs. actual frequencies for debugging

## Installation

1. Build the program:

   ```bash
   make build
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

- `thresholdTemp`: Temperature threshold in °C (default 80.0)
  - CLI: `--threshold <float>`
  - Env: `THERMALD_NG_THRESHOLD_TEMP=<float>`
- `buffer`: Hysteresis buffer in °C (default 5.0)
  - CLI: `--buffer <float>`
  - Env: `THERMALD_NG_BUFFER=<float>`
- `pollInterval`: Polling interval (default 5s)
  - CLI: `--poll <duration>`
  - Env: `THERMALD_NG_POLL_INTERVAL=<duration>`

The throttling adjusts the maximum CPU frequency to the next available frequency step in the CPU's frequency table, using the full range from minimum to maximum available frequencies.

Logs include set vs. actual frequencies for debugging.

For systemd, edit `/etc/qcomthermald/config.env` to set environment variables, or use drop-in files:

```bash
sudo systemctl edit qcomthermald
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

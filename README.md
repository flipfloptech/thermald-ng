# Qualcomm CPU Temperature Monitor (qcomthermald)

This is a systemd service that monitors CPU temperature and adjusts the maximum CPU frequency to prevent overheating on Qualcomm processors.

## Features

- Monitors CPU temperature against a configurable threshold with hysteresis
- Gradually adjusts maximum CPU frequency in steps when temperature exceeds threshold + buffer (throttling down)
- Gradually restores frequency when temperature drops below threshold - buffer (throttling up)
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

   This will install the binary to `/usr/local/bin/`, the systemd service to `/etc/systemd/system/`, and the config file to `/etc/qcomthermald/`.

3. Enable and start the service:

   ```bash
   sudo systemctl daemon-reload
   sudo systemctl enable qcomthermald
   sudo systemctl start qcomthermald
   ```

4. Check status:

   ```bash
   sudo systemctl status qcomthermald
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
sudo journalctl -u qcomthermald -f
```

## Configuration

The service can be configured via command-line flags or environment variables. Environment variables can be set in the config file `/etc/qcomthermald/config.env`, which is sourced by the systemd service.

- `thresholdTemp`: Temperature threshold in °C (default 80.0)
  - CLI: `--threshold <float>`
  - Env: `QCOMTHERMALD_THRESHOLD_TEMP=<float>`
- `buffer`: Hysteresis buffer in °C (default 5.0)
  - CLI: `--buffer <float>`
  - Env: `QCOMTHERMALD_BUFFER=<float>`
- `pollInterval`: Polling interval (default 5s)
  - CLI: `--poll <duration>`
  - Env: `QCOMTHERMALD_POLL_INTERVAL=<duration>`
- `minFreq`: Minimum frequency in kHz (default 0, uses detected hardware min)
  - CLI: `--min-freq <int>`
  - Env: `QCOMTHERMALD_MIN_FREQ=<int>`
- `maxFreq`: Maximum frequency in kHz (default 0, uses detected hardware max)
  - CLI: `--max-freq <int>`
  - Env: `QCOMTHERMALD_MAX_FREQ=<int>`
- `stepFreq`: Frequency adjustment step in kHz (default 100000)
  - CLI: `--step-freq <int>`
  - Env: `QCOMTHERMALD_STEP_FREQ=<int>`

Configured frequencies must be within the detected hardware min and max; otherwise, hardware values are used and a warning is logged. The step frequency must be positive.

The throttling now adjusts the maximum CPU frequency gradually by the step value when temperature is outside the threshold ranges, rather than switching abruptly between min and max. Logs include set vs. actual frequencies for debugging.

For systemd, edit `/etc/qcomthermald/config.env` to set environment variables, or use drop-in files:

```bash
sudo systemctl edit qcomthermald
```

Add:

```
[Service]
Environment=QCOMTHERMALD_THRESHOLD_TEMP=75
Environment=QCOMTHERMALD_BUFFER=3
Environment=QCOMTHERMALD_MIN_FREQ=100000
Environment=QCOMTHERMALD_MAX_FREQ=2000000
Environment=QCOMTHERMALD_STEP_FREQ=200000
```

Or pass arguments in ExecStart (edit the service file):

```
ExecStart=/usr/local/bin/qcomthermald --threshold 75 --buffer 3 --min-freq 100000 --max-freq 2000000 --step-freq 200000
```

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
   cd ./qcomthermald
   go build -o qcomthermald main.go
   ```

2. Copy the service file to systemd:

   ```bash
   sudo cp qcomthermald.service /etc/systemd/system/
   ```

3. Reload systemd and start the service:

   ```bash
   sudo systemctl daemon-reload
   sudo systemctl enable qcomthermald
   sudo systemctl start qcomthermald
   ```

4. Check status:

   ```bash
   sudo systemctl status qcomthermald
   ```

## Logs

View logs with:

```bash
sudo journalctl -u qcomthermald -f
```

## Configuration

The service can be configured via command-line flags or environment variables:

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

For systemd, set environment variables in the service file or use drop-in files:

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

Or pass arguments in ExecStart:

```
ExecStart=/path/to/qcomthermald --threshold 75 --buffer 3 --min-freq 100000 --max-freq 2000000 --step-freq 200000
```

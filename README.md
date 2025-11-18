# Qualcomm CPU Temperature Monitor (qcomthermald)

This is a systemd service that monitors CPU temperature and adjusts the maximum CPU frequency to prevent overheating on Qualcomm processors.

## Features

- Monitors CPU temperature against a threshold (80°C with 5°C hysteresis)
- Lowers max CPU frequency to min when temperature exceeds threshold + buffer
- Restores max frequency when temperature drops below threshold - buffer
- Polls every 5 seconds
- Averages all CPU thermal zones for accurate temperature reading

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

For systemd, set environment variables in the service file or use drop-in files:

```bash
sudo systemctl edit qcomthermald
```

Add:

```
[Service]
Environment=QCOMTHERMALD_THRESHOLD_TEMP=75
Environment=QCOMTHERMALD_BUFFER=3
```

Or pass arguments in ExecStart:

```
ExecStart=/path/to/qcomthermald --threshold 75 --buffer 3
```

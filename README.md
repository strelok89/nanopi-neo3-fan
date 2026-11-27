# NanoPi NEO3 PWM Fan Control

Lightweight Go daemon for regulating a 2-pin 5V fan connected to the FriendlyElec **NanoPi NEO3** OEM fan header (`GPIO2_A6 / PWM2`, `ff1b0020.pwm`).

## Features
- Auto-detects `pwmfan` `hwmon` or raw sysfs PWM (`ff1b0020.pwm`)
- Exponential moving average (EMA) temperature smoothing + hysteresis (`TEMP_ON` / `TEMP_OFF`) to prevent on/off cycling
- Minimum duty step deadband (`MIN_STEP_PCT`)
- Configurable via `/etc/default/nanopi-fan` or CLI flags without recompiling
- Startup kickstart pulse (`KICKSTART_MS`) so 5V fans don't stall at low duty cycles
- Cleanly stops the fan on `SIGINT` / `SIGTERM`

## Build (`linux/arm64`)

```bash
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -ldflags="-s -w" -o nanopi-fan .
```

## Install on NanoPi NEO3

```bash
sudo cp nanopi-fan /usr/local/bin/nanopi-fan
sudo chmod +x /usr/local/bin/nanopi-fan
sudo cp nanopi-fan.env /etc/default/nanopi-fan
sudo cp nanopi-fan.service /etc/systemd/system/nanopi-fan.service
sudo systemctl daemon-reload
sudo systemctl enable --now nanopi-fan.service
```

## Configuration (`/etc/default/nanopi-fan`)

| Variable | Default | Description |
| :--- | :--- | :--- |
| `TEMP_ON` | `38000` | Turn-on temperature in millidegrees C (`38.0 °C`) |
| `TEMP_OFF` | `34000` | Turn-off temperature in millidegrees C (`34.0 °C`) |
| `TEMP_MAX` | `75000` | Temperature for 100% fan speed (`75.0 °C`) |
| `MIN_PCT` | `15` | Minimum fan duty cycle (%) when running |
| `MIN_STEP_PCT` | `3` | Minimum duty % change before updating PWM |
| `POLL_SEC` | `5` | Thermal polling interval (seconds) |
| `PERIOD_NS` | `1000000` | PWM period in nanoseconds (`1000000` = 1 kHz) |
| `KICKSTART_MS` | `500` | 100% startup pulse duration (ms) when starting from 0% |

After editing `/etc/default/nanopi-fan`, apply changes with:

```bash
sudo systemctl restart nanopi-fan.service
```

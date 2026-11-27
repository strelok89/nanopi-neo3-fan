package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const thermalFile = "/sys/class/thermal/thermal_zone0/temp"

type config struct {
	tempOn      int
	tempOff     int
	tempMax     int
	minPct      int
	minStepPct  int
	pollSec     int
	periodNs    int
	kickstartMs int
}

type fanController struct {
	mode     string // "hwmon" or "sysfs"
	hwmonPWM string
	pwmDir   string
	periodNs int
}

func envInt(key string, def int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Invalid %s=%q, using default %d: %v\n", key, v, def, err)
		return def
	}
	return n
}

func loadConfig() config {
	cfg := config{
		tempOn:      envInt("TEMP_ON", 38000),
		tempOff:     envInt("TEMP_OFF", 34000),
		tempMax:     envInt("TEMP_MAX", 75000),
		minPct:      envInt("MIN_PCT", 15),
		minStepPct:  envInt("MIN_STEP_PCT", 3),
		pollSec:     envInt("POLL_SEC", 5),
		periodNs:    envInt("PERIOD_NS", 1000000),
		kickstartMs: envInt("KICKSTART_MS", 500),
	}

	flag.IntVar(&cfg.tempOn, "temp-on", cfg.tempOn, "Turn-on temperature in millidegrees C")
	flag.IntVar(&cfg.tempOff, "temp-off", cfg.tempOff, "Turn-off temperature in millidegrees C")
	flag.IntVar(&cfg.tempMax, "temp-max", cfg.tempMax, "100% speed temperature in millidegrees C")
	flag.IntVar(&cfg.minPct, "min-pct", cfg.minPct, "Minimum duty cycle percentage when running")
	flag.IntVar(&cfg.minStepPct, "min-step-pct", cfg.minStepPct, "Minimum duty % change before updating PWM")
	flag.IntVar(&cfg.pollSec, "poll-sec", cfg.pollSec, "Polling interval in seconds")
	flag.IntVar(&cfg.periodNs, "period-ns", cfg.periodNs, "PWM period in nanoseconds")
	flag.IntVar(&cfg.kickstartMs, "kickstart-ms", cfg.kickstartMs, "Kickstart pulse duration in ms")
	flag.Parse()

	if cfg.minPct < 0 {
		cfg.minPct = 0
	} else if cfg.minPct > 100 {
		cfg.minPct = 100
	}
	if cfg.pollSec < 1 {
		cfg.pollSec = 1
	}
	return cfg
}

func writeSysfs(path, val string) error {
	return os.WriteFile(path, []byte(val), 0644)
}

func readSysfsInt(path string) (int, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

func detectFan(periodNs int) (*fanController, error) {
	hwmons, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, h := range hwmons {
		nameBytes, err := os.ReadFile(filepath.Join(h, "name"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(nameBytes))
		pwmPath := filepath.Join(h, "pwm1")
		if (name == "pwmfan" || name == "pwm-fan") && fileExists(pwmPath) {
			_ = writeSysfs(filepath.Join(h, "pwm1_enable"), "1")
			return &fanController{mode: "hwmon", hwmonPWM: pwmPath}, nil
		}
	}

	chips, _ := filepath.Glob("/sys/class/pwm/pwmchip*")
	for _, chip := range chips {
		resolved, err := filepath.EvalSymlinks(chip)
		if err != nil || !strings.Contains(resolved, "ff1b0020") {
			continue
		}
		pwmDir := filepath.Join(chip, "pwm0")
		if !fileExists(pwmDir) {
			if err := writeSysfs(filepath.Join(chip, "export"), "0"); err != nil {
				return nil, fmt.Errorf("export pwm0: %w", err)
			}
			time.Sleep(200 * time.Millisecond)
		}
		_ = writeSysfs(filepath.Join(pwmDir, "enable"), "0")
		_ = writeSysfs(filepath.Join(pwmDir, "duty_cycle"), "0")
		if err := writeSysfs(filepath.Join(pwmDir, "period"), strconv.Itoa(periodNs)); err != nil {
			return nil, fmt.Errorf("set period: %w", err)
		}
		if err := writeSysfs(filepath.Join(pwmDir, "polarity"), "normal"); err != nil {
			return nil, fmt.Errorf("set polarity: %w", err)
		}
		if err := writeSysfs(filepath.Join(pwmDir, "enable"), "1"); err != nil {
			return nil, fmt.Errorf("enable pwm0: %w", err)
		}
		return &fanController{mode: "sysfs", pwmDir: pwmDir, periodNs: periodNs}, nil
	}

	return nil, fmt.Errorf("neither pwmfan hwmon nor ff1b0020.pwm found")
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (f *fanController) setSpeedPct(pct int) error {
	if f.mode == "hwmon" {
		val := pct * 255 / 100
		return writeSysfs(f.hwmonPWM, strconv.Itoa(val))
	}
	duty := pct * f.periodNs / 100
	return writeSysfs(filepath.Join(f.pwmDir, "duty_cycle"), strconv.Itoa(duty))
}

func computeTargetPct(temp int, running bool, cfg config) (int, bool) {
	if !running {
		if temp >= cfg.tempOn {
			running = true
		}
	} else if temp < cfg.tempOff {
		running = false
	}

	if !running {
		return 0, false
	}
	if temp >= cfg.tempMax || cfg.tempMax <= cfg.tempOn {
		return 100, true
	}
	spanTemp := cfg.tempMax - cfg.tempOn
	spanPct := 100 - cfg.minPct
	delta := temp - cfg.tempOn
	if delta < 0 {
		delta = 0
	}
	return cfg.minPct + (delta*spanPct)/spanTemp, true
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func main() {
	cfg := loadConfig()
	fan, err := detectFan(cfg.periodNs)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("NanoPi NEO3 fan control started (mode=%s, on=%.1fC, off=%.1fC, max=%.1fC, min=%d%%, step=%d%%)\n",
		fan.mode, float64(cfg.tempOn)/1000.0, float64(cfg.tempOff)/1000.0, float64(cfg.tempMax)/1000.0, cfg.minPct, cfg.minStepPct)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	running := false
	lastPct := -1
	emaTemp := -1
	ticker := time.NewTicker(time.Duration(cfg.pollSec) * time.Second)
	defer ticker.Stop()

	update := func() {
		rawTemp, err := readSysfsInt(thermalFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to read thermal zone: %v\n", err)
			return
		}
		if emaTemp < 0 {
			emaTemp = rawTemp
		} else {
			// Smooth temperature (alpha = 0.3) to avoid bouncing on short CPU spikes
			emaTemp = (emaTemp*7 + rawTemp*3) / 10
		}

		var targetPct int
		targetPct, running = computeTargetPct(emaTemp, running, cfg)

		shouldUpdate := lastPct < 0 ||
			(targetPct == 0 && lastPct != 0) ||
			(targetPct == 100 && lastPct != 100) ||
			(lastPct == 0 && targetPct > 0) ||
			absInt(targetPct-lastPct) >= cfg.minStepPct

		if shouldUpdate {
			if lastPct <= 0 && targetPct > 0 && targetPct < 80 && cfg.kickstartMs > 0 {
				_ = fan.setSpeedPct(100)
				time.Sleep(time.Duration(cfg.kickstartMs) * time.Millisecond)
			}
			if err := fan.setSpeedPct(targetPct); err != nil {
				fmt.Fprintf(os.Stderr, "Failed to set fan speed: %v\n", err)
				return
			}
			fmt.Printf("Temp: %.1fC (raw %.1fC) -> Fan: %d%%\n", float64(emaTemp)/1000.0, float64(rawTemp)/1000.0, targetPct)
			lastPct = targetPct
		}
	}

	update()
	for {
		select {
		case <-sigCh:
			_ = fan.setSpeedPct(0)
			fmt.Println("Shutting down, fan stopped.")
			return
		case <-ticker.C:
			update()
		}
	}
}

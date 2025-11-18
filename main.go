package main

import (
	"fmt"
	"io/ioutil"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"flag"
)

var (
	thresholdTemp      = 80.0 // °C
	buffer             = 5.0  // °C hysteresis
	pollInterval       = 5 * time.Second
	configuredMinFreq  = 0      // kHz, 0 means use detected min
	configuredMaxFreq  = 0      // kHz, 0 means use detected max
	configuredStepFreq = 100000 // kHz, frequency step
)

func init() {
	if env := os.Getenv("QCOMTHERMALD_THRESHOLD_TEMP"); env != "" {
		if val, err := strconv.ParseFloat(env, 64); err == nil {
			thresholdTemp = val
		}
	}
	if env := os.Getenv("QCOMTHERMALD_BUFFER"); env != "" {
		if val, err := strconv.ParseFloat(env, 64); err == nil {
			buffer = val
		}
	}
	if env := os.Getenv("QCOMTHERMALD_POLL_INTERVAL"); env != "" {
		if val, err := time.ParseDuration(env); err == nil {
			pollInterval = val
		}
	}
	if env := os.Getenv("QCOMTHERMALD_MIN_FREQ"); env != "" {
		if val, err := strconv.Atoi(env); err == nil {
			configuredMinFreq = val
		}
	}
	if env := os.Getenv("QCOMTHERMALD_MAX_FREQ"); env != "" {
		if val, err := strconv.Atoi(env); err == nil {
			configuredMaxFreq = val
		}
	}
	if env := os.Getenv("QCOMTHERMALD_STEP_FREQ"); env != "" {
		if val, err := strconv.Atoi(env); err == nil {
			configuredStepFreq = val
		}
	}
}

func readFile(path string) (string, error) {
	data, err := ioutil.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func writeFile(path, content string) error {
	return ioutil.WriteFile(path, []byte(content), 0644)
}

func getCurrentMaxFreq() (int, error) {
	str, err := readFile("/sys/devices/system/cpu/cpu0/cpufreq/scaling_max_freq")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(str)
}

func getCPUFreqs() (minFreq, maxFreq int, err error) {
	minStr, err := readFile("/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_min_freq")
	if err != nil {
		return 0, 0, err
	}
	maxStr, err := readFile("/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq")
	if err != nil {
		return 0, 0, err
	}
	minFreq, err = strconv.Atoi(minStr)
	if err != nil {
		return 0, 0, err
	}
	maxFreq, err = strconv.Atoi(maxStr)
	if err != nil {
		return 0, 0, err
	}
	return minFreq, maxFreq, nil
}

func getCPUTemp() (float64, error) {
	thermalDir := "/sys/class/thermal"
	entries, err := ioutil.ReadDir(thermalDir)
	if err != nil {
		return 0, err
	}

	var temps []float64
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "thermal_zone") {
			typePath := fmt.Sprintf("%s/%s/type", thermalDir, entry.Name())
			typeStr, err := readFile(typePath)
			if err != nil {
				continue
			}
			if strings.Contains(typeStr, "cpu") {
				tempPath := fmt.Sprintf("%s/%s/temp", thermalDir, entry.Name())
				tempStr, err := readFile(tempPath)
				if err != nil {
					continue
				}
				tempMilli, err := strconv.Atoi(tempStr)
				if err != nil {
					continue
				}
				temps = append(temps, float64(tempMilli)/1000.0)
			}
		}
	}

	if len(temps) == 0 {
		return 0, fmt.Errorf("no CPU thermal zones found")
	}

	sum := 0.0
	for _, t := range temps {
		sum += t
	}
	return sum / float64(len(temps)), nil
}

func setMaxFreq(freq int) error {
	cpus, err := ioutil.ReadDir("/sys/devices/system/cpu")
	if err != nil {
		return err
	}
	for _, cpu := range cpus {
		if strings.HasPrefix(cpu.Name(), "cpu") && cpu.Name() != "cpufreq" && cpu.Name() != "cpuidle" {
			path := fmt.Sprintf("/sys/devices/system/cpu/%s/cpufreq/scaling_max_freq", cpu.Name())
			if err := writeFile(path, strconv.Itoa(freq)); err != nil {
				log.Printf("Failed to set max freq for %s: %v", cpu.Name(), err)
			}
		}
	}
	return nil
}

func main() {
	flag.Usage = func() {
		minFreq, maxFreq, err := getCPUFreqs()
		if err != nil {
			fmt.Printf("Failed to get CPU freqs: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Usage of %s:\n", os.Args[0])
		fmt.Printf("  -buffer float\n        Hysteresis buffer in °C (default %.1f, env: QCOMTHERMALD_BUFFER)\n", buffer)
		fmt.Printf("  -max-freq int\n        Maximum frequency in kHz (default %d, detected max %d kHz, env: QCOMTHERMALD_MAX_FREQ)\n", configuredMaxFreq, maxFreq)
		fmt.Printf("  -min-freq int\n        Minimum frequency in kHz (default %d, detected min %d kHz, env: QCOMTHERMALD_MIN_FREQ)\n", configuredMinFreq, minFreq)
		fmt.Printf("  -poll duration\n        Poll interval (default %s, env: QCOMTHERMALD_POLL_INTERVAL)\n", pollInterval)
		fmt.Printf("  -step-freq int\n        Frequency step in kHz (default %d, env: QCOMTHERMALD_STEP_FREQ)\n", configuredStepFreq)
		fmt.Printf("  -threshold float\n        Threshold temperature in °C (default %.1f, env: QCOMTHERMALD_THRESHOLD_TEMP)\n", thresholdTemp)
	}

	flag.Float64Var(&thresholdTemp, "threshold", thresholdTemp, "Threshold temperature in °C")
	flag.Float64Var(&buffer, "buffer", buffer, "Hysteresis buffer in °C")
	flag.DurationVar(&pollInterval, "poll", pollInterval, "Poll interval")
	flag.IntVar(&configuredMinFreq, "min-freq", configuredMinFreq, "Minimum frequency in kHz (0 to use detected min)")
	flag.IntVar(&configuredMaxFreq, "max-freq", configuredMaxFreq, "Maximum frequency in kHz (0 to use detected max)")
	flag.IntVar(&configuredStepFreq, "step-freq", configuredStepFreq, "Frequency step in kHz")
	flag.Parse()

	minFreq, maxFreq, err := getCPUFreqs()
	if err != nil {
		log.Fatalf("Failed to get CPU freqs: %v", err)
	}

	effectiveMinFreq := minFreq
	if configuredMinFreq > 0 && configuredMinFreq >= minFreq && configuredMinFreq <= maxFreq {
		effectiveMinFreq = configuredMinFreq
	} else if configuredMinFreq > 0 {
		log.Printf("Configured min freq %d kHz out of range [%d, %d], using detected min %d kHz", configuredMinFreq, minFreq, maxFreq, minFreq)
	}

	effectiveMaxFreq := maxFreq
	if configuredMaxFreq > 0 && configuredMaxFreq >= minFreq && configuredMaxFreq <= maxFreq {
		effectiveMaxFreq = configuredMaxFreq
	} else if configuredMaxFreq > 0 {
		log.Printf("Configured max freq %d kHz out of range [%d, %d], using detected max %d kHz", configuredMaxFreq, minFreq, maxFreq, maxFreq)
	}

	effectiveStepFreq := configuredStepFreq
	if effectiveStepFreq <= 0 {
		log.Fatalf("Step frequency must be positive, got %d", effectiveStepFreq)
	}

	log.Printf("Hardware min freq: %d kHz, max freq: %d kHz", minFreq, maxFreq)
	log.Printf("Effective min freq: %d kHz, max freq: %d kHz, step: %d kHz", effectiveMinFreq, effectiveMaxFreq, effectiveStepFreq)

	currentMaxFreq := effectiveMaxFreq
	for {
		temp, err := getCPUTemp()
		if err != nil {
			log.Printf("Failed to get CPU temp: %v", err)
			time.Sleep(pollInterval)
			continue
		}

		extra := ""
		if temp > thresholdTemp+buffer {
			if currentMaxFreq > effectiveMinFreq {
				oldFreq := currentMaxFreq
				currentMaxFreq -= effectiveStepFreq
				if currentMaxFreq < effectiveMinFreq {
					currentMaxFreq = effectiveMinFreq
				}
				if err := setMaxFreq(currentMaxFreq); err != nil {
					log.Printf("Failed to set freq: %v", err)
				} else {
					actual, err := getCurrentMaxFreq()
					if err != nil {
						log.Printf("Failed to read back freq: %v", err)
						actual = currentMaxFreq
					}
					extra = fmt.Sprintf(" (throttling: %d -> %d kHz, actual %d kHz)", oldFreq, currentMaxFreq, actual)
				}
			}
		} else if temp < thresholdTemp-buffer {
			if currentMaxFreq < effectiveMaxFreq {
				oldFreq := currentMaxFreq
				currentMaxFreq += effectiveStepFreq
				if currentMaxFreq > effectiveMaxFreq {
					currentMaxFreq = effectiveMaxFreq
				}
				if err := setMaxFreq(currentMaxFreq); err != nil {
					log.Printf("Failed to set freq: %v", err)
				} else {
					actual, err := getCurrentMaxFreq()
					if err != nil {
						log.Printf("Failed to read back freq: %v", err)
						actual = currentMaxFreq
					}
					extra = fmt.Sprintf(" (restoring: %d -> %d kHz, actual %d kHz)", oldFreq, currentMaxFreq, actual)
				}
			}
		}

		log.Printf("CPU temp: %.1f°C%s", temp, extra)

		time.Sleep(pollInterval)
	}
}

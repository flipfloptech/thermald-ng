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
	thresholdTemp = 80.0 // °C
	buffer        = 5.0  // °C hysteresis
	pollInterval  = 5 * time.Second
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
	flag.Float64Var(&thresholdTemp, "threshold", thresholdTemp, "Threshold temperature in °C")
	flag.Float64Var(&buffer, "buffer", buffer, "Hysteresis buffer in °C")
	flag.DurationVar(&pollInterval, "poll", pollInterval, "Poll interval")
	flag.Parse()

	minFreq, maxFreq, err := getCPUFreqs()
	if err != nil {
		log.Fatalf("Failed to get CPU freqs: %v", err)
	}
	log.Printf("Min freq: %d kHz, Max freq: %d kHz", minFreq, maxFreq)

	throttled := false
	for {
		temp, err := getCPUTemp()
		if err != nil {
			log.Printf("Failed to get CPU temp: %v", err)
			time.Sleep(pollInterval)
			continue
		}
		log.Printf("CPU temp: %.1f°C", temp)

		if !throttled && temp > thresholdTemp+buffer {
			log.Println("Temperature too high, throttling CPU")
			if err := setMaxFreq(minFreq); err != nil {
				log.Printf("Failed to throttle: %v", err)
			}
			throttled = true
		} else if throttled && temp < thresholdTemp-buffer {
			log.Println("Temperature low enough, restoring CPU freq")
			if err := setMaxFreq(maxFreq); err != nil {
				log.Printf("Failed to restore: %v", err)
			}
			throttled = false
		}

		time.Sleep(pollInterval)
	}
}

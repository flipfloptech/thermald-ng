package main

import (
	"fmt"
	"io/ioutil"
	"log"
	"os"
	"sort"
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

func getAvailableFreqs() ([]int, error) {
	str, err := readFile("/sys/devices/system/cpu/cpu0/cpufreq/scaling_available_frequencies")
	if err != nil {
		return nil, err
	}
	parts := strings.Fields(str)
	freqs := make([]int, len(parts))
	for i, p := range parts {
		freqs[i], err = strconv.Atoi(p)
		if err != nil {
			return nil, err
		}
	}
	// Sort ascending
	sort.Ints(freqs)
	return freqs, nil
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
		availableFreqs, err := getAvailableFreqs()
		if err != nil {
			fmt.Printf("Failed to get available frequencies: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Usage of %s:\n", os.Args[0])
		fmt.Printf("  -buffer float\n        Hysteresis buffer in °C (default %.1f, env: QCOMTHERMALD_BUFFER)\n", buffer)
		fmt.Printf("  -poll duration\n        Poll interval (default %s, env: QCOMTHERMALD_POLL_INTERVAL)\n", pollInterval)
		fmt.Printf("  -threshold float\n        Threshold temperature in °C (default %.1f, env: QCOMTHERMALD_THRESHOLD_TEMP)\n", thresholdTemp)
		fmt.Printf("Available CPU frequencies: %v kHz\n", availableFreqs)
	}

	flag.Float64Var(&thresholdTemp, "threshold", thresholdTemp, "Threshold temperature in °C")
	flag.Float64Var(&buffer, "buffer", buffer, "Hysteresis buffer in °C")
	flag.DurationVar(&pollInterval, "poll", pollInterval, "Poll interval")
	flag.Parse()

	availableFreqs, err := getAvailableFreqs()
	if err != nil {
		log.Fatalf("Failed to get available frequencies: %v", err)
	}

	minIndex := 0
	maxIndex := len(availableFreqs) - 1

	log.Printf("Available frequencies: %v", availableFreqs)
	log.Printf("Using full frequency range: %d to %d kHz", availableFreqs[minIndex], availableFreqs[maxIndex])

	// Get current max freq to set initial index
	currentMax, err := getCurrentMaxFreq()
	currentIndex := maxIndex
	if err != nil {
		log.Printf("Failed to get current max freq, starting at max: %v", err)
	} else {
		currentIndex = -1
		for i, f := range availableFreqs {
			if f == currentMax {
				currentIndex = i
				break
			}
		}
		if currentIndex == -1 {
			log.Printf("Current max freq %d kHz not in available list, starting at max", currentMax)
			currentIndex = maxIndex
		} else {
			log.Printf("Starting with current max freq: %d kHz (index %d)", currentMax, currentIndex)
		}
	}
	for {
		temp, err := getCPUTemp()
		if err != nil {
			log.Printf("Failed to get CPU temp: %v", err)
			time.Sleep(pollInterval)
			continue
		}

		extra := ""
		if temp > thresholdTemp+buffer {
			if currentIndex > minIndex {
				oldFreq := availableFreqs[currentIndex]
				currentIndex--
				newFreq := availableFreqs[currentIndex]
				if err := setMaxFreq(newFreq); err != nil {
					log.Printf("Failed to set freq: %v", err)
				} else {
					actual, err := getCurrentMaxFreq()
					if err != nil {
						log.Printf("Failed to read back freq: %v", err)
						actual = newFreq
					}
					extra = fmt.Sprintf(" (throttling: %d -> %d kHz, actual %d kHz)", oldFreq, newFreq, actual)
				}
			}
		} else if temp < thresholdTemp-buffer {
			if currentIndex < maxIndex {
				oldFreq := availableFreqs[currentIndex]
				currentIndex++
				newFreq := availableFreqs[currentIndex]
				if err := setMaxFreq(newFreq); err != nil {
					log.Printf("Failed to set freq: %v", err)
				} else {
					actual, err := getCurrentMaxFreq()
					if err != nil {
						log.Printf("Failed to read back freq: %v", err)
						actual = newFreq
					}
					extra = fmt.Sprintf(" (restoring: %d -> %d kHz, actual %d kHz)", oldFreq, newFreq, actual)
				}
			}
		}

		log.Printf("CPU temp: %.1f°C%s", temp, extra)

		time.Sleep(pollInterval)
	}
}

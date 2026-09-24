// thermald-ng monitors CPU temperature and steps the maximum CPU frequency
// up or down through the hardware's frequency table to prevent overheating.
// When the cpufreq driver exports no discrete table (amd-pstate, intel_pstate),
// a table is synthesized between the hardware min and max frequencies.
// With fan boost enabled it additionally forces hwmon-controlled fans to full
// speed when the throttle floor is reached and the CPU is still overheating.
package main

import (
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// version is stamped at build time via -ldflags "-X main.version=<git rev>"
// (Makefile, nix flake). Empty for a plain `go build`, in which case
// buildVersion falls back to the VCS info Go embeds automatically.
var version = ""

// buildVersion returns the stamped version, the embedded git revision, or
// "unknown" when neither is available.
func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		rev := ""
		dirty := false
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
		if rev != "" {
			if len(rev) > 12 {
				rev = rev[:12]
			}
			if dirty {
				rev += "-dirty"
			}
			return rev
		}
	}
	return "unknown"
}

// Sysfs roots. Package-level so tests can point them at a fake tree.
var (
	cpuBase     = "/sys/devices/system/cpu"
	thermalBase = "/sys/class/thermal"
	hwmonBase   = "/sys/class/hwmon"
	acpiBase    = "/sys/firmware/acpi"
)

// Configuration defaults, overridable via environment variables and CLI flags
// (flags take precedence).
var (
	thresholdTemp = 90.0 // °C
	buffer        = 5.0  // °C hysteresis
	pollInterval  = 5 * time.Second
	cooldown      = 60 * time.Second // min time between a frequency change and a restore step
	steps         = 10               // synthesized table size when the driver exports none
	logInterval   = 5 * time.Minute  // min time between routine temperature log lines
	minFreq       = 0                // kHz throttle floor; 0 selects half the table max
	fanBoost      = false            // force fans to max when out of throttle steps
	dryRun        = false
)

// pwm*_enable values defined by the hwmon sysfs interface. Drivers without a
// duty-cycle knob (e.g. hp-wmi) still accept these two modes when the
// firmware implements fan control at all.
const (
	pwmModeMax  = "0" // full speed
	pwmModeAuto = "2" // firmware/hardware automatic control
)

// hwmon device names that report CPU temperature, used when no thermal zone
// has a "cpu" type (typical on x86 desktops/laptops).
var cpuHwmonNames = map[string]bool{
	"k10temp":     true, // AMD
	"zenpower":    true, // AMD (out-of-tree)
	"coretemp":    true, // Intel
	"cpu_thermal": true, // various ARM SoCs
	"soc_thermal": true,
}

func loadEnvConfig() {
	if env := os.Getenv("THERMALD_NG_THRESHOLD_TEMP"); env != "" {
		if val, err := strconv.ParseFloat(env, 64); err == nil {
			thresholdTemp = val
		} else {
			log.Printf("Ignoring invalid THERMALD_NG_THRESHOLD_TEMP=%q: %v", env, err)
		}
	}
	if env := os.Getenv("THERMALD_NG_BUFFER"); env != "" {
		if val, err := strconv.ParseFloat(env, 64); err == nil {
			buffer = val
		} else {
			log.Printf("Ignoring invalid THERMALD_NG_BUFFER=%q: %v", env, err)
		}
	}
	if env := os.Getenv("THERMALD_NG_POLL_INTERVAL"); env != "" {
		if val, err := time.ParseDuration(env); err == nil {
			pollInterval = val
		} else {
			log.Printf("Ignoring invalid THERMALD_NG_POLL_INTERVAL=%q: %v", env, err)
		}
	}
	if env := os.Getenv("THERMALD_NG_COOLDOWN"); env != "" {
		if val, err := time.ParseDuration(env); err == nil {
			cooldown = val
		} else {
			log.Printf("Ignoring invalid THERMALD_NG_COOLDOWN=%q: %v", env, err)
		}
	}
	if env := os.Getenv("THERMALD_NG_STEPS"); env != "" {
		if val, err := strconv.Atoi(env); err == nil {
			steps = val
		} else {
			log.Printf("Ignoring invalid THERMALD_NG_STEPS=%q: %v", env, err)
		}
	}
	if env := os.Getenv("THERMALD_NG_LOG_INTERVAL"); env != "" {
		if val, err := time.ParseDuration(env); err == nil {
			logInterval = val
		} else {
			log.Printf("Ignoring invalid THERMALD_NG_LOG_INTERVAL=%q: %v", env, err)
		}
	}
	if env := os.Getenv("THERMALD_NG_MIN_FREQ"); env != "" {
		if val, err := strconv.Atoi(env); err == nil {
			minFreq = val
		} else {
			log.Printf("Ignoring invalid THERMALD_NG_MIN_FREQ=%q: %v", env, err)
		}
	}
	if env := os.Getenv("THERMALD_NG_FAN_BOOST"); env != "" {
		if val, err := strconv.ParseBool(env); err == nil {
			fanBoost = val
		} else {
			log.Printf("Ignoring invalid THERMALD_NG_FAN_BOOST=%q: %v", env, err)
		}
	}
}

func readFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0644)
}

// isCPUDir reports whether name is a per-CPU sysfs directory such as "cpu0",
// excluding siblings like "cpufreq", "cpuidle", and "hotplug".
func isCPUDir(name string) bool {
	suffix, ok := strings.CutPrefix(name, "cpu")
	if !ok || suffix == "" {
		return false
	}
	for _, r := range suffix {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// synthesizeTable returns n evenly spaced frequencies from min to max
// inclusive, for drivers that accept arbitrary scaling_max_freq values.
func synthesizeTable(min, max, n int) []int {
	freqs := make([]int, n)
	span := max - min
	for i := 0; i < n; i++ {
		freqs[i] = min + span*i/(n-1)
	}
	return freqs
}

// getAvailableFreqs returns the sorted frequency table and a description of
// its source: the driver's scaling_available_frequencies when present,
// otherwise a table synthesized between cpuinfo_min_freq and cpuinfo_max_freq.
func getAvailableFreqs() ([]int, string, error) {
	cpufreq := filepath.Join(cpuBase, "cpu0", "cpufreq")
	str, err := readFile(filepath.Join(cpufreq, "scaling_available_frequencies"))
	if err == nil {
		parts := strings.Fields(str)
		if len(parts) == 0 {
			return nil, "", fmt.Errorf("empty frequency table in %s", cpufreq)
		}
		freqs := make([]int, len(parts))
		for i, p := range parts {
			freqs[i], err = strconv.Atoi(p)
			if err != nil {
				return nil, "", err
			}
		}
		sort.Ints(freqs)
		return freqs, "driver table", nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, "", err
	}

	// No table exported (amd-pstate, intel_pstate): synthesize one.
	minStr, err := readFile(filepath.Join(cpufreq, "cpuinfo_min_freq"))
	if err != nil {
		return nil, "", fmt.Errorf("driver exports no frequency table and cpuinfo_min_freq is unreadable: %w", err)
	}
	maxStr, err := readFile(filepath.Join(cpufreq, "cpuinfo_max_freq"))
	if err != nil {
		return nil, "", fmt.Errorf("driver exports no frequency table and cpuinfo_max_freq is unreadable: %w", err)
	}
	minF, err := strconv.Atoi(minStr)
	if err != nil {
		return nil, "", fmt.Errorf("invalid cpuinfo_min_freq: %w", err)
	}
	maxF, err := strconv.Atoi(maxStr)
	if err != nil {
		return nil, "", fmt.Errorf("invalid cpuinfo_max_freq: %w", err)
	}
	if maxF <= minF {
		return nil, "", fmt.Errorf("invalid frequency range %d-%d kHz", minF, maxF)
	}
	source := fmt.Sprintf("synthesized %d steps from %d-%d kHz range", steps, minF, maxF)
	return synthesizeTable(minF, maxF, steps), source, nil
}

func getCurrentMaxFreq() (int, error) {
	str, err := readFile(filepath.Join(cpuBase, "cpu0", "cpufreq", "scaling_max_freq"))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(str)
}

// getCPUTemp averages CPU temperatures from thermal zones whose type mentions
// "cpu", falling back to known CPU hwmon sensors (k10temp, coretemp, ...)
// when no such zone exists.
func getCPUTemp() (float64, error) {
	temp, zoneErr := zoneCPUTemp()
	if zoneErr == nil {
		return temp, nil
	}
	temp, hwmonErr := hwmonCPUTemp()
	if hwmonErr == nil {
		return temp, nil
	}
	return 0, fmt.Errorf("thermal zones: %v; hwmon: %v", zoneErr, hwmonErr)
}

func zoneCPUTemp() (float64, error) {
	entries, err := os.ReadDir(thermalBase)
	if err != nil {
		return 0, err
	}

	var temps []float64
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "thermal_zone") {
			continue
		}
		zone := filepath.Join(thermalBase, entry.Name())
		typeStr, err := readFile(filepath.Join(zone, "type"))
		if err != nil || !strings.Contains(strings.ToLower(typeStr), "cpu") {
			continue
		}
		tempStr, err := readFile(filepath.Join(zone, "temp"))
		if err != nil {
			continue
		}
		tempMilli, err := strconv.Atoi(tempStr)
		if err != nil {
			continue
		}
		temps = append(temps, float64(tempMilli)/1000.0)
	}

	if len(temps) == 0 {
		return 0, fmt.Errorf("no CPU thermal zones found in %s", thermalBase)
	}
	return average(temps), nil
}

func hwmonCPUTemp() (float64, error) {
	entries, err := os.ReadDir(hwmonBase)
	if err != nil {
		return 0, err
	}

	var temps []float64
	for _, entry := range entries {
		dir := filepath.Join(hwmonBase, entry.Name())
		name, err := readFile(filepath.Join(dir, "name"))
		if err != nil || !cpuHwmonNames[name] {
			continue
		}
		inputs, _ := filepath.Glob(filepath.Join(dir, "temp*_input"))
		for _, input := range inputs {
			str, err := readFile(input)
			if err != nil {
				continue
			}
			milli, err := strconv.Atoi(str)
			if err != nil {
				continue
			}
			temps = append(temps, float64(milli)/1000.0)
		}
	}

	if len(temps) == 0 {
		return 0, fmt.Errorf("no CPU hwmon sensors found in %s", hwmonBase)
	}
	return average(temps), nil
}

func average(vals []float64) float64 {
	sum := 0.0
	for _, v := range vals {
		sum += v
	}
	return sum / float64(len(vals))
}

// tempWindow accumulates the temperature range observed between routine log
// lines so the daemon can log a summary instead of every poll.
type tempWindow struct {
	min, max float64
	samples  int
}

func (w *tempWindow) add(temp float64) {
	if w.samples == 0 || temp < w.min {
		w.min = temp
	}
	if w.samples == 0 || temp > w.max {
		w.max = temp
	}
	w.samples++
}

// summary describes the window's range, e.g. ", range 62.8-78.9°C over 60
// polls". It is empty for single-sample windows or when the range is too
// narrow to add information.
func (w *tempWindow) summary() string {
	if w.samples < 2 || w.max-w.min < 0.1 {
		return ""
	}
	return fmt.Sprintf(", range %.1f-%.1f°C over %d polls", w.min, w.max, w.samples)
}

func (w *tempWindow) reset() {
	*w = tempWindow{}
}

// setMaxFreq writes freq to scaling_max_freq of every CPU. Partial failures
// (e.g. offline CPUs) are logged; an error is returned only if no CPU could
// be updated. In dry-run mode it only logs the intended write.
func setMaxFreq(freq int) error {
	if dryRun {
		log.Printf("dry-run: would set scaling_max_freq to %d kHz on all CPUs", freq)
		return nil
	}
	entries, err := os.ReadDir(cpuBase)
	if err != nil {
		return err
	}
	var errs []error
	updated := 0
	for _, entry := range entries {
		if !isCPUDir(entry.Name()) {
			continue
		}
		path := filepath.Join(cpuBase, entry.Name(), "cpufreq", "scaling_max_freq")
		if err := writeFile(path, strconv.Itoa(freq)); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", entry.Name(), err))
			continue
		}
		updated++
	}
	if updated == 0 {
		if len(errs) == 0 {
			return fmt.Errorf("no CPU directories found in %s", cpuBase)
		}
		return errors.Join(errs...)
	}
	for _, e := range errs {
		log.Printf("setMaxFreq: %v", e)
	}
	return nil
}

// findFanControls returns every hwmon pwm*_enable attribute, sorted. These
// accept 0 (full speed) and 2 (automatic control) even on drivers that
// export no pwm duty-cycle knob (e.g. hp-wmi).
func findFanControls() []string {
	paths, _ := filepath.Glob(filepath.Join(hwmonBase, "hwmon*", "pwm*_enable"))
	sort.Strings(paths)
	return paths
}

// probeWrite writes the attribute's current value back to it, verifying it
// accepts writes without changing state. This detects drivers that expose an
// attribute the firmware then rejects: hp-wmi on some models (e.g. ZBook
// Ultra G1a) returns EINVAL for every pwm1_enable write. In dry-run mode a
// permission error is not disqualifying, so probing works without root.
func probeWrite(path string) error {
	cur, err := readFile(path)
	if err != nil {
		return err
	}
	err = writeFile(path, cur)
	if err != nil && dryRun && errors.Is(err, os.ErrPermission) {
		return nil
	}
	return err
}

// fanBooster raises cooling to maximum and restores the previous state
// afterwards. It is the cooling step below the throttle floor: engaged when
// the CPU is still overheating with no frequency step left.
type fanBooster struct {
	mechanism  string            // description for logs
	paths      []string          // attributes written on engage
	boostVal   string            // value meaning "maximum cooling"
	releaseVal string            // fallback when the saved value is boostVal
	saved      map[string]string // value at engage time, restored on release
	active     bool
}

// newFanBooster selects the boost mechanism: hwmon pwm*_enable controls that
// accept writes (fans forced to full speed), falling back to the ACPI
// platform profile (switched to performance, the firmware's most aggressive
// fan curve) when no pwm control works. Returns an error describing every
// rejected candidate when neither mechanism is available.
func newFanBooster() (*fanBooster, error) {
	var errs []error
	var pwm []string
	for _, path := range findFanControls() {
		if err := probeWrite(path); err != nil {
			log.Printf("fan boost: skipping %s: %v", path, err)
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		pwm = append(pwm, path)
	}
	if len(pwm) > 0 {
		return &fanBooster{
			mechanism:  "hwmon pwm",
			paths:      pwm,
			boostVal:   pwmModeMax,
			releaseVal: pwmModeAuto,
			saved:      make(map[string]string),
		}, nil
	}

	profile := filepath.Join(acpiBase, "platform_profile")
	choices, err := readFile(filepath.Join(acpiBase, "platform_profile_choices"))
	if err != nil {
		errs = append(errs, fmt.Errorf("platform profile: %w", err))
		return nil, errors.Join(errs...)
	}
	if !slices.Contains(strings.Fields(choices), "performance") {
		errs = append(errs, fmt.Errorf("platform profile: no performance choice in %q", choices))
		return nil, errors.Join(errs...)
	}
	if err := probeWrite(profile); err != nil {
		errs = append(errs, fmt.Errorf("platform profile: %w", err))
		return nil, errors.Join(errs...)
	}
	return &fanBooster{
		mechanism:  "platform profile",
		paths:      []string{profile},
		boostVal:   "performance",
		releaseVal: "balanced",
		saved:      make(map[string]string),
	}, nil
}

// engage raises every control to the boost value, remembering each control's
// current value. Partial failures are logged; an error is returned only if
// no control could be updated. In dry-run mode it only logs and tracks state.
func (b *fanBooster) engage() error {
	if b.active {
		return nil
	}
	if dryRun {
		log.Printf("dry-run: would engage fan boost (%s) via %v", b.mechanism, b.paths)
		b.active = true
		return nil
	}
	var errs []error
	updated := 0
	for _, path := range b.paths {
		val, err := readFile(path)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		if err := writeFile(path, b.boostVal); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		b.saved[path] = val
		updated++
	}
	if updated == 0 {
		return errors.Join(errs...)
	}
	for _, e := range errs {
		log.Printf("fan boost: %v", e)
	}
	b.active = true
	return nil
}

// release restores every control engaged wrote to its saved value. A saved
// value equal to the boost value (e.g. left over from a crashed instance)
// falls back to releaseVal so nothing stays stuck at maximum. Failures are
// logged, not returned: a control stuck at full speed is loud but safe.
func (b *fanBooster) release() {
	if !b.active {
		return
	}
	b.active = false
	if dryRun {
		log.Printf("dry-run: would release fan boost (%s) via %v", b.mechanism, b.paths)
		return
	}
	for _, path := range b.paths {
		val, ok := b.saved[path]
		if !ok {
			continue
		}
		if val == b.boostVal {
			val = b.releaseVal
		}
		if err := writeFile(path, val); err != nil {
			log.Printf("fan boost release: %s: %v", path, err)
		}
		delete(b.saved, path)
	}
}

// targetIndex returns the frequency-table index to move to for the given
// temperature: one step down when above threshold+buffer, one step up when
// below threshold-buffer and canRestore is set, unchanged inside the
// hysteresis band or at the table edges. Down-steps ignore canRestore so
// overheating is always acted on immediately.
func targetIndex(temp, threshold, buffer float64, current, min, max int, canRestore bool) int {
	switch {
	case temp > threshold+buffer && current > min:
		return current - 1
	case temp < threshold-buffer && current < max && canRestore:
		return current + 1
	}
	return current
}

// minIndexFor returns the index of the lowest table entry the throttler may
// set: the smallest frequency >= floor. When the floor exceeds the whole
// table it clamps to the last entry (the caller rejects that as leaving no
// throttle headroom).
func minIndexFor(freqs []int, floor int) int {
	for i, f := range freqs {
		if f >= floor {
			return i
		}
	}
	return len(freqs) - 1
}

// nearestIndex returns the index of the table entry closest to freq.
func nearestIndex(freqs []int, freq int) int {
	best := 0
	for i, f := range freqs {
		if abs(f-freq) < abs(freqs[best]-freq) {
			best = i
		}
	}
	return best
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// initialIndex maps the current max frequency to the nearest table position,
// falling back to the highest entry when it cannot be read.
func initialIndex(freqs []int, currentMax int, readErr error) int {
	if readErr != nil {
		log.Printf("Failed to read current max freq, starting at table max: %v", readErr)
		return len(freqs) - 1
	}
	i := nearestIndex(freqs, currentMax)
	if freqs[i] == currentMax {
		log.Printf("Starting with current max freq: %d kHz (index %d)", currentMax, i)
	} else {
		log.Printf("Current max freq %d kHz not in table, adopting nearest step %d kHz (index %d)", currentMax, freqs[i], i)
	}
	return i
}

func main() {
	loadEnvConfig()

	flag.Float64Var(&thresholdTemp, "threshold", thresholdTemp, "Threshold temperature in °C (env: THERMALD_NG_THRESHOLD_TEMP)")
	flag.Float64Var(&buffer, "buffer", buffer, "Hysteresis buffer in °C (env: THERMALD_NG_BUFFER)")
	flag.DurationVar(&pollInterval, "poll", pollInterval, "Poll interval (env: THERMALD_NG_POLL_INTERVAL)")
	flag.DurationVar(&cooldown, "cooldown", cooldown, "Minimum time after a frequency change before stepping back up (env: THERMALD_NG_COOLDOWN)")
	flag.IntVar(&steps, "steps", steps, "Frequency steps to synthesize when the driver exports no table (env: THERMALD_NG_STEPS)")
	flag.DurationVar(&logInterval, "log-interval", logInterval, "Minimum time between routine temperature log lines; 0 logs every poll (env: THERMALD_NG_LOG_INTERVAL)")
	flag.IntVar(&minFreq, "min-freq", minFreq, "Lowest frequency in kHz the throttler may set; 0 selects half the table max (env: THERMALD_NG_MIN_FREQ)")
	flag.BoolVar(&fanBoost, "fan-boost", fanBoost, "Force fans to max speed when the throttle floor is reached and the CPU is still above threshold+buffer (env: THERMALD_NG_FAN_BOOST)")
	flag.BoolVar(&dryRun, "dry-run", dryRun, "Log intended frequency changes without writing to sysfs")
	showVersion := flag.Bool("version", false, "Print the version (git revision) and exit")
	flag.Usage = func() {
		out := flag.CommandLine.Output()
		fmt.Fprintf(out, "Usage of %s:\n", os.Args[0])
		flag.PrintDefaults()
		if freqs, source, err := getAvailableFreqs(); err == nil {
			fmt.Fprintf(out, "Available CPU frequencies (%s): %v kHz\n", source, freqs)
		} else {
			fmt.Fprintf(out, "Available CPU frequencies: unavailable (%v)\n", err)
		}
	}
	flag.Parse()

	if *showVersion {
		fmt.Printf("thermald-ng %s\n", buildVersion())
		return
	}
	log.Printf("thermald-ng %s", buildVersion())

	if pollInterval <= 0 {
		log.Fatalf("Poll interval must be positive, got %s", pollInterval)
	}
	if buffer < 0 {
		log.Fatalf("Hysteresis buffer must be non-negative, got %.1f", buffer)
	}
	if cooldown < 0 {
		log.Fatalf("Cooldown must be non-negative, got %s", cooldown)
	}
	if steps < 2 {
		log.Fatalf("Steps must be at least 2, got %d", steps)
	}
	if logInterval < 0 {
		log.Fatalf("Log interval must be non-negative, got %s", logInterval)
	}
	if minFreq < 0 {
		log.Fatalf("Min freq must be non-negative, got %d", minFreq)
	}

	availableFreqs, source, err := getAvailableFreqs()
	if err != nil {
		log.Fatalf("Failed to get available frequencies: %v", err)
	}

	maxIndex := len(availableFreqs) - 1

	// Never throttle below the floor: capping every core at the table's
	// lowest frequencies can make the system unresponsive.
	floor := minFreq
	if floor == 0 {
		floor = availableFreqs[maxIndex] / 2
	}
	minIndex := minIndexFor(availableFreqs, floor)
	if minIndex >= maxIndex {
		log.Fatalf("Min freq %d kHz leaves no throttle step below table max %d kHz", floor, availableFreqs[maxIndex])
	}

	var fans *fanBooster
	if fanBoost {
		var err error
		fans, err = newFanBooster()
		if err != nil {
			log.Fatalf("Fan boost enabled but no working mechanism found: %v", err)
		}
		log.Printf("Fan boost enabled via %s: %v", fans.mechanism, fans.paths)
	}

	log.Printf("Available frequencies (%s): %v kHz", source, availableFreqs)
	log.Printf("Throttle range %d-%d kHz (floor %d kHz, %d of %d steps usable)", availableFreqs[minIndex], availableFreqs[maxIndex], floor, maxIndex-minIndex+1, len(availableFreqs))
	log.Printf("Threshold %.1f°C, buffer %.1f°C, poll interval %s, restore cooldown %s, log interval %s", thresholdTemp, buffer, pollInterval, cooldown, logInterval)
	if dryRun {
		log.Printf("Dry-run mode: no frequencies will be written")
	}

	currentMax, readErr := getCurrentMaxFreq()
	currentIndex := initialIndex(availableFreqs, currentMax, readErr)

	// On shutdown the cap is restored to the table max so a stopped service
	// never leaves the CPU throttled.
	restoreFreq := availableFreqs[maxIndex]

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	// Zero value: nothing has been throttled yet, so the first poll may
	// restore immediately.
	var lastChange time.Time

	// Zero value: the first poll always logs, then routine lines are rate
	// limited to one per logInterval, summarizing the range in between.
	var lastLog time.Time
	var window tempWindow

	for {
		// Something else (power profiles, firmware) may have changed the cap
		// since the last poll; adopt the new position instead of fighting it.
		if actual, err := getCurrentMaxFreq(); err == nil {
			if idx := nearestIndex(availableFreqs, actual); idx != currentIndex {
				log.Printf("Max freq changed externally to %d kHz, re-syncing (index %d -> %d)", actual, currentIndex, idx)
				currentIndex = idx
				lastChange = time.Now()
			}
		}

		temp, err := getCPUTemp()
		if err != nil {
			log.Printf("Failed to get CPU temp: %v", err)
		} else {
			window.add(temp)
			canRestore := time.Since(lastChange) >= cooldown
			extra := ""
			changed := false
			// The fan boost is the cooling step below the throttle floor:
			// engaged immediately when overheating with no frequency step
			// left, released (cooldown permitting) before the cap may step
			// back up.
			if fans != nil {
				switch {
				case !fans.active && temp > thresholdTemp+buffer && currentIndex == minIndex:
					if err := fans.engage(); err != nil {
						log.Printf("Failed to engage fan boost: %v", err)
					} else {
						lastChange = time.Now()
						changed = true
						extra = fmt.Sprintf(" (throttle floor reached, fan boost engaged via %s)", fans.mechanism)
					}
				case fans.active && temp < thresholdTemp-buffer && canRestore:
					fans.release()
					lastChange = time.Now()
					changed = true
					extra = " (fan boost released)"
				}
			}
			// The cap may only step back up once the cooldown has elapsed
			// and the fan boost has been released.
			canRestore = time.Since(lastChange) >= cooldown && (fans == nil || !fans.active)
			if target := targetIndex(temp, thresholdTemp, buffer, currentIndex, minIndex, maxIndex, canRestore); target != currentIndex {
				action := "throttling"
				if target > currentIndex {
					action = "restoring"
				}
				oldFreq := availableFreqs[currentIndex]
				newFreq := availableFreqs[target]
				if err := setMaxFreq(newFreq); err != nil {
					log.Printf("Failed to set freq: %v", err)
				} else {
					currentIndex = target
					lastChange = time.Now()
					changed = true
					actual, err := getCurrentMaxFreq()
					if err != nil {
						log.Printf("Failed to read back freq: %v", err)
						actual = newFreq
					}
					extra = fmt.Sprintf(" (%s: %d -> %d kHz, actual %d kHz)", action, oldFreq, newFreq, actual)
				}
			} else if extra == "" && !canRestore && targetIndex(temp, thresholdTemp, buffer, currentIndex, minIndex, maxIndex, true) != currentIndex {
				remaining := (cooldown - time.Since(lastChange)).Round(time.Second)
				extra = fmt.Sprintf(" (restore deferred, cooldown %s remaining)", remaining)
			}
			// Frequency changes always log; routine lines at most once per
			// logInterval, summarizing the temperature range in between.
			if changed || time.Since(lastLog) >= logInterval || lastLog.IsZero() {
				log.Printf("CPU temp: %.1f°C%s%s", temp, window.summary(), extra)
				window.reset()
				lastLog = time.Now()
			}
		}

		select {
		case sig := <-sigCh:
			log.Printf("Received %s, restoring max frequency to %d kHz (table max)", sig, restoreFreq)
			if fans != nil && fans.active {
				log.Printf("Releasing fan boost")
				fans.release()
			}
			if err := setMaxFreq(restoreFreq); err != nil {
				log.Printf("Failed to restore max freq: %v", err)
			}
			return
		case <-ticker.C:
		}
	}
}

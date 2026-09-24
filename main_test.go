package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeCPUBase builds a fake /sys/devices/system/cpu tree and points cpuBase
// at it for the duration of the test.
func fakeCPUBase(t *testing.T, files map[string]string, dirs ...string) string {
	t.Helper()
	base := t.TempDir()
	for _, d := range dirs {
		if err := os.MkdirAll(filepath.Join(base, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for path, content := range files {
		full := filepath.Join(base, path)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	old := cpuBase
	cpuBase = base
	t.Cleanup(func() { cpuBase = old })
	return base
}

// fakeThermalBase builds a fake /sys/class/thermal tree with one zone per
// (type, temp) pair and points thermalBase at it.
func fakeThermalBase(t *testing.T, zones []struct{ typ, temp string }) {
	t.Helper()
	base := t.TempDir()
	for i, z := range zones {
		dir := filepath.Join(base, "thermal_zone"+string(rune('0'+i)))
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "type"), []byte(z.typ+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "temp"), []byte(z.temp+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	old := thermalBase
	thermalBase = base
	t.Cleanup(func() { thermalBase = old })
}

// fakeHwmonBase builds a fake /sys/class/hwmon tree with one device per
// (name, temp files) pair and points hwmonBase at it.
func fakeHwmonBase(t *testing.T, devices map[string]map[string]string) {
	t.Helper()
	base := t.TempDir()
	i := 0
	for name, files := range devices {
		dir := filepath.Join(base, "hwmon"+string(rune('0'+i)))
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "name"), []byte(name+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		for file, content := range files {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(content+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}
		i++
	}
	old := hwmonBase
	hwmonBase = base
	t.Cleanup(func() { hwmonBase = old })
}

func TestIsCPUDir(t *testing.T) {
	cases := map[string]bool{
		"cpu0":    true,
		"cpu12":   true,
		"cpu":     false,
		"cpufreq": false,
		"cpuidle": false,
		"hotplug": false,
		"cpu0a":   false,
		"power":   false,
	}
	for name, want := range cases {
		if got := isCPUDir(name); got != want {
			t.Errorf("isCPUDir(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestGetAvailableFreqs(t *testing.T) {
	fakeCPUBase(t, map[string]string{
		"cpu0/cpufreq/scaling_available_frequencies": "1200000 300000 900000\n",
	})
	freqs, _, err := getAvailableFreqs()
	if err != nil {
		t.Fatal(err)
	}
	want := []int{300000, 900000, 1200000}
	if len(freqs) != len(want) {
		t.Fatalf("got %v, want %v", freqs, want)
	}
	for i := range want {
		if freqs[i] != want[i] {
			t.Fatalf("got %v, want %v (sorted ascending)", freqs, want)
		}
	}
}

func TestGetAvailableFreqsEmpty(t *testing.T) {
	fakeCPUBase(t, map[string]string{
		"cpu0/cpufreq/scaling_available_frequencies": "\n",
	})
	if _, _, err := getAvailableFreqs(); err == nil {
		t.Fatal("expected error for empty frequency table")
	}
}

func TestGetAvailableFreqsSynthesized(t *testing.T) {
	// No scaling_available_frequencies (amd-pstate/intel_pstate): the table
	// must be synthesized from the cpuinfo min/max range.
	fakeCPUBase(t, map[string]string{
		"cpu0/cpufreq/cpuinfo_min_freq": "625000\n",
		"cpu0/cpufreq/cpuinfo_max_freq": "3000000\n",
	})
	oldSteps := steps
	steps = 10
	defer func() { steps = oldSteps }()

	freqs, source, err := getAvailableFreqs()
	if err != nil {
		t.Fatal(err)
	}
	if len(freqs) != 10 {
		t.Fatalf("got %d entries, want 10: %v", len(freqs), freqs)
	}
	if freqs[0] != 625000 || freqs[9] != 3000000 {
		t.Fatalf("table must span the full range, got %v", freqs)
	}
	if !strings.Contains(source, "synthesized") {
		t.Errorf("source = %q, want mention of synthesis", source)
	}
}

func TestGetAvailableFreqsNoSource(t *testing.T) {
	fakeCPUBase(t, nil, "cpu0/cpufreq")
	if _, _, err := getAvailableFreqs(); err == nil {
		t.Fatal("expected error when neither table nor min/max exist")
	}
}

func TestSynthesizeTable(t *testing.T) {
	freqs := synthesizeTable(625000, 3000000, 10)
	if len(freqs) != 10 {
		t.Fatalf("got %d entries, want 10", len(freqs))
	}
	if freqs[0] != 625000 {
		t.Errorf("first entry = %d, want exact min 625000", freqs[0])
	}
	if freqs[9] != 3000000 {
		t.Errorf("last entry = %d, want exact max 3000000", freqs[9])
	}
	for i := 1; i < len(freqs); i++ {
		if freqs[i] <= freqs[i-1] {
			t.Fatalf("table not strictly ascending: %v", freqs)
		}
	}
}

func TestMinIndexFor(t *testing.T) {
	freqs := []int{300000, 900000, 1200000}
	cases := []struct {
		floor int
		want  int
	}{
		{0, 0},       // no floor keeps the whole table
		{300000, 0},  // exact match on first entry
		{500000, 1},  // between entries rounds up to the next step
		{900000, 1},  // exact match
		{9999999, 2}, // above range clamps to last (rejected by main)
	}
	for _, c := range cases {
		if got := minIndexFor(freqs, c.floor); got != c.want {
			t.Errorf("minIndexFor(%d) = %d, want %d", c.floor, got, c.want)
		}
	}
}

func TestNearestIndex(t *testing.T) {
	freqs := []int{300000, 900000, 1200000}
	cases := []struct {
		freq int
		want int
	}{
		{900000, 1},  // exact match
		{550000, 0},  // closer to 300000
		{700000, 1},  // closer to 900000
		{100000, 0},  // below range clamps to first
		{9999999, 2}, // above range clamps to last
	}
	for _, c := range cases {
		if got := nearestIndex(freqs, c.freq); got != c.want {
			t.Errorf("nearestIndex(%d) = %d, want %d", c.freq, got, c.want)
		}
	}
}

func TestGetCurrentMaxFreq(t *testing.T) {
	fakeCPUBase(t, map[string]string{
		"cpu0/cpufreq/scaling_max_freq": "900000\n",
	})
	got, err := getCurrentMaxFreq()
	if err != nil {
		t.Fatal(err)
	}
	if got != 900000 {
		t.Fatalf("got %d, want 900000", got)
	}
}

func TestGetCPUTemp(t *testing.T) {
	fakeThermalBase(t, []struct{ typ, temp string }{
		{"cpu-0-0-usr", "50000"},
		{"CPU-therm", "70000"},
		{"gpu-usr", "90000"}, // must be ignored
	})
	temp, err := getCPUTemp()
	if err != nil {
		t.Fatal(err)
	}
	if temp != 60.0 {
		t.Fatalf("got %.1f, want 60.0 (average of cpu zones only)", temp)
	}
}

func TestGetCPUTempHwmonFallback(t *testing.T) {
	// Only non-CPU thermal zones (e.g. acpitz on x86): temperature must come
	// from a known CPU hwmon device, ignoring unrelated sensors.
	fakeThermalBase(t, []struct{ typ, temp string }{
		{"acpitz", "25000"},
	})
	fakeHwmonBase(t, map[string]map[string]string{
		"k10temp": {"temp1_input": "74125"},
		"nvme":    {"temp1_input": "46850"},
	})
	temp, err := getCPUTemp()
	if err != nil {
		t.Fatal(err)
	}
	if temp != 74.125 {
		t.Fatalf("got %.3f, want 74.125 (k10temp only)", temp)
	}
}

func TestGetCPUTempNoSources(t *testing.T) {
	fakeThermalBase(t, []struct{ typ, temp string }{
		{"gpu-usr", "90000"},
	})
	fakeHwmonBase(t, map[string]map[string]string{
		"nvme": {"temp1_input": "46850"},
	})
	if _, err := getCPUTemp(); err == nil {
		t.Fatal("expected error when no CPU temperature source exists")
	}
}

func TestSetMaxFreq(t *testing.T) {
	base := fakeCPUBase(t, map[string]string{
		"cpu0/cpufreq/scaling_max_freq": "1200000",
		"cpu1/cpufreq/scaling_max_freq": "1200000",
	}, "cpufreq", "cpuidle", "hotplug")

	if err := setMaxFreq(600000); err != nil {
		t.Fatal(err)
	}
	for _, cpu := range []string{"cpu0", "cpu1"} {
		data, err := os.ReadFile(filepath.Join(base, cpu, "cpufreq", "scaling_max_freq"))
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != "600000" {
			t.Errorf("%s: got %q, want 600000", cpu, data)
		}
	}
	// Non-CPU siblings must not gain a scaling_max_freq file.
	for _, dir := range []string{"cpufreq", "cpuidle", "hotplug"} {
		if _, err := os.Stat(filepath.Join(base, dir, "cpufreq", "scaling_max_freq")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("unexpected write into %s", dir)
		}
	}
}

func TestSetMaxFreqPartialFailure(t *testing.T) {
	// cpu1 has no cpufreq directory (e.g. offline CPU): the write must still
	// succeed for cpu0.
	base := fakeCPUBase(t, map[string]string{
		"cpu0/cpufreq/scaling_max_freq": "1200000",
	}, "cpu1")

	if err := setMaxFreq(600000); err != nil {
		t.Fatalf("expected success with one writable CPU, got %v", err)
	}
	data, err := os.ReadFile(filepath.Join(base, "cpu0", "cpufreq", "scaling_max_freq"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "600000" {
		t.Errorf("cpu0: got %q, want 600000", data)
	}
}

func TestSetMaxFreqAllFail(t *testing.T) {
	fakeCPUBase(t, nil, "cpu0", "cpu1")
	if err := setMaxFreq(600000); err == nil {
		t.Fatal("expected error when no CPU can be updated")
	}
}

// fakeAcpiBase builds a fake /sys/firmware/acpi tree and points acpiBase at
// it.
func fakeAcpiBase(t *testing.T, files map[string]string) {
	t.Helper()
	base := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(base, name), []byte(content+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	old := acpiBase
	acpiBase = base
	t.Cleanup(func() { acpiBase = old })
}

// pwmBooster returns a fanBooster for the given pwm*_enable paths, bypassing
// mechanism selection.
func pwmBooster(paths []string) *fanBooster {
	return &fanBooster{
		mechanism:  "hwmon pwm",
		paths:      paths,
		boostVal:   pwmModeMax,
		releaseVal: pwmModeAuto,
		saved:      make(map[string]string),
	}
}

func TestFindFanControls(t *testing.T) {
	fakeHwmonBase(t, map[string]map[string]string{
		"hp":      {"pwm1_enable": "2"},
		"nct":     {"pwm1_enable": "5", "pwm2_enable": "5", "fan1_input": "1200"},
		"chip":    {"temp1_input": "50000"},
		"k10temp": {"temp1_input": "74125"},
	})
	controls := findFanControls()
	if len(controls) != 3 {
		t.Fatalf("got %d controls (%v), want 3", len(controls), controls)
	}
	for _, c := range controls {
		if !strings.HasSuffix(c, "_enable") || !strings.Contains(filepath.Base(c), "pwm") {
			t.Errorf("unexpected control %q", c)
		}
	}
}

func TestFanBoosterEngageRelease(t *testing.T) {
	fakeHwmonBase(t, map[string]map[string]string{
		"hp": {"pwm1_enable": "2"},
	})
	b := pwmBooster(findFanControls())

	if err := b.engage(); err != nil {
		t.Fatal(err)
	}
	if !b.active {
		t.Fatal("booster not active after engage")
	}
	data, err := os.ReadFile(b.paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != pwmModeMax {
		t.Fatalf("after engage: got %q, want %q (max)", data, pwmModeMax)
	}

	// A second engage while active must be a no-op, not re-save the mode.
	if err := b.engage(); err != nil {
		t.Fatal(err)
	}

	b.release()
	if b.active {
		t.Fatal("booster still active after release")
	}
	data, err = os.ReadFile(b.paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "2" {
		t.Fatalf("after release: got %q, want %q (saved mode)", data, "2")
	}

	// Releasing when inactive must not write anything.
	if err := os.WriteFile(b.paths[0], []byte("1"), 0644); err != nil {
		t.Fatal(err)
	}
	b.release()
	data, _ = os.ReadFile(b.paths[0])
	if string(data) != "1" {
		t.Fatalf("release while inactive wrote %q, want untouched %q", data, "1")
	}
}

func TestFanBoosterReleaseNeverRestoresMax(t *testing.T) {
	// A control already at full speed when engaged (e.g. left over from a
	// crashed instance) must be released to automatic, not back to max.
	fakeHwmonBase(t, map[string]map[string]string{
		"hp": {"pwm1_enable": "0"},
	})
	b := pwmBooster(findFanControls())
	if err := b.engage(); err != nil {
		t.Fatal(err)
	}
	b.release()
	data, err := os.ReadFile(b.paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != pwmModeAuto {
		t.Fatalf("after release: got %q, want %q (auto)", data, pwmModeAuto)
	}
}

func TestFanBoosterPartialFailure(t *testing.T) {
	// One control path missing (e.g. device unbound since discovery): the
	// engage must still succeed for the remaining control.
	fakeHwmonBase(t, map[string]map[string]string{
		"hp": {"pwm1_enable": "2"},
	})
	controls := findFanControls()
	b := pwmBooster(append([]string{filepath.Join(hwmonBase, "hwmon9", "pwm1_enable")}, controls...))

	if err := b.engage(); err != nil {
		t.Fatalf("expected success with one writable control, got %v", err)
	}
	data, err := os.ReadFile(controls[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != pwmModeMax {
		t.Fatalf("got %q, want %q (max)", data, pwmModeMax)
	}
}

func TestFanBoosterEngageAllFail(t *testing.T) {
	fakeHwmonBase(t, map[string]map[string]string{
		"hp": {"temp1_input": "50000"},
	})
	b := pwmBooster([]string{filepath.Join(hwmonBase, "hwmon9", "pwm1_enable")})
	if err := b.engage(); err == nil {
		t.Fatal("expected error when no control can be updated")
	}
	if b.active {
		t.Fatal("booster must not become active when every control failed")
	}
}

func TestFanBoosterDryRun(t *testing.T) {
	fakeHwmonBase(t, map[string]map[string]string{
		"hp": {"pwm1_enable": "2"},
	})
	oldDryRun := dryRun
	dryRun = true
	defer func() { dryRun = oldDryRun }()

	b := pwmBooster(findFanControls())
	if err := b.engage(); err != nil {
		t.Fatal(err)
	}
	if !b.active {
		t.Fatal("dry-run engage must still track state")
	}
	data, err := os.ReadFile(b.paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "2\n" {
		t.Fatalf("dry-run engage wrote to sysfs: got %q", data)
	}
	b.release()
	if b.active {
		t.Fatal("dry-run release must clear state")
	}
}

func TestNewFanBoosterPrefersPwm(t *testing.T) {
	fakeHwmonBase(t, map[string]map[string]string{
		"hp": {"pwm1_enable": "2"},
	})
	fakeAcpiBase(t, map[string]string{
		"platform_profile":         "balanced",
		"platform_profile_choices": "low-power balanced performance",
	})
	b, err := newFanBooster()
	if err != nil {
		t.Fatal(err)
	}
	if b.mechanism != "hwmon pwm" {
		t.Fatalf("mechanism = %q, want hwmon pwm", b.mechanism)
	}
	if len(b.paths) != 1 {
		t.Fatalf("paths = %v, want one pwm control", b.paths)
	}
}

func TestNewFanBoosterFallsBackToProfile(t *testing.T) {
	// The pwm control rejects writes (firmware without fan control, e.g.
	// hp-wmi on a ZBook Ultra G1a): the booster must fall back to the ACPI
	// platform profile.
	fakeHwmonBase(t, map[string]map[string]string{
		"hp": {"pwm1_enable": "2"},
	})
	ro, _ := filepath.Glob(filepath.Join(hwmonBase, "hwmon*", "pwm1_enable"))
	if err := os.Chmod(ro[0], 0444); err != nil {
		t.Fatal(err)
	}
	fakeAcpiBase(t, map[string]string{
		"platform_profile":         "balanced",
		"platform_profile_choices": "low-power balanced performance",
	})
	b, err := newFanBooster()
	if err != nil {
		t.Fatal(err)
	}
	if b.mechanism != "platform profile" {
		t.Fatalf("mechanism = %q, want platform profile", b.mechanism)
	}

	if err := b.engage(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(b.paths[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "performance" {
		t.Fatalf("after engage: got %q, want performance", data)
	}
	b.release()
	data, _ = os.ReadFile(b.paths[0])
	if string(data) != "balanced" {
		t.Fatalf("after release: got %q, want balanced (saved profile)", data)
	}
}

func TestNewFanBoosterProfileWithoutPerformance(t *testing.T) {
	fakeHwmonBase(t, map[string]map[string]string{
		"chip": {"temp1_input": "50000"},
	})
	fakeAcpiBase(t, map[string]string{
		"platform_profile":         "balanced",
		"platform_profile_choices": "low-power balanced",
	})
	if _, err := newFanBooster(); err == nil {
		t.Fatal("expected error when the profile offers no performance choice")
	}
}

func TestNewFanBoosterNoMechanism(t *testing.T) {
	fakeHwmonBase(t, map[string]map[string]string{
		"chip": {"temp1_input": "50000"},
	})
	fakeAcpiBase(t, nil)
	_, err := newFanBooster()
	if err == nil {
		t.Fatal("expected error when neither mechanism exists")
	}
	if !strings.Contains(err.Error(), "platform profile") {
		t.Errorf("error %q must mention the platform profile candidate", err)
	}
}

func TestTargetIndex(t *testing.T) {
	const (
		threshold = 80.0
		buf       = 5.0
		min       = 0
		max       = 3
	)
	cases := []struct {
		name       string
		temp       float64
		current    int
		canRestore bool
		want       int
	}{
		{"hot steps down", 90, 2, true, 1},
		{"hot clamps at min", 90, 0, true, 0},
		{"cool steps up", 70, 1, true, 2},
		{"cool clamps at max", 70, 3, true, 3},
		{"inside band holds", 82, 2, true, 2},
		{"at threshold+buffer holds", 85, 2, true, 2},
		{"at threshold-buffer holds", 75, 2, true, 2},
		{"cool but cooling off holds", 70, 1, false, 1},
		{"hot steps down despite cooldown", 90, 2, false, 1},
		{"inside band holds during cooldown", 82, 2, false, 2},
	}
	for _, c := range cases {
		if got := targetIndex(c.temp, threshold, buf, c.current, min, max, c.canRestore); got != c.want {
			t.Errorf("%s: targetIndex(%.1f, current=%d, canRestore=%v) = %d, want %d", c.name, c.temp, c.current, c.canRestore, got, c.want)
		}
	}
}

func TestTempWindow(t *testing.T) {
	var w tempWindow
	if got := w.summary(); got != "" {
		t.Errorf("empty window summary = %q, want empty", got)
	}

	w.add(64.0)
	if got := w.summary(); got != "" {
		t.Errorf("single-sample summary = %q, want empty", got)
	}

	w.add(78.9)
	w.add(62.8)
	want := ", range 62.8-78.9°C over 3 polls"
	if got := w.summary(); got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}

	w.reset()
	if got := w.summary(); got != "" {
		t.Errorf("summary after reset = %q, want empty", got)
	}

	// A flat window adds no information, so the summary stays empty.
	w.add(64.0)
	w.add(64.0)
	w.add(64.0)
	if got := w.summary(); got != "" {
		t.Errorf("flat window summary = %q, want empty", got)
	}
}

func TestInitialIndex(t *testing.T) {
	freqs := []int{300000, 900000, 1200000}
	if got := initialIndex(freqs, 900000, nil); got != 1 {
		t.Errorf("matching freq: got %d, want 1", got)
	}
	if got := initialIndex(freqs, 555555, nil); got != 0 {
		t.Errorf("off-table freq: got %d, want 0 (nearest step)", got)
	}
	if got := initialIndex(freqs, 0, errors.New("read failed")); got != 2 {
		t.Errorf("read error: got %d, want 2 (table max)", got)
	}
}

package sys

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type Metrics struct {
	Load                [3]float64
	CPUs                int
	MemTotal, MemUsed   uint64 // bytes
	SwapTotal, SwapUsed uint64
	DiskTotal, DiskUsed uint64 // "/"
	Uptime              time.Duration
}

// ReadMetrics reads /proc and statfs. Missing pieces stay zero (e.g. not on Linux).
func ReadMetrics() Metrics {
	m := Metrics{CPUs: runtime.NumCPU()}
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		f := strings.Fields(string(b))
		for i := 0; i < 3 && i < len(f); i++ {
			m.Load[i], _ = strconv.ParseFloat(f[i], 64)
		}
	}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		kv := map[string]uint64{}
		for _, ln := range strings.Split(string(b), "\n") {
			f := strings.Fields(ln)
			if len(f) >= 2 {
				v, _ := strconv.ParseUint(f[1], 10, 64)
				kv[strings.TrimSuffix(f[0], ":")] = v * 1024
			}
		}
		m.MemTotal, m.MemUsed = kv["MemTotal"], kv["MemTotal"]-kv["MemAvailable"]
		m.SwapTotal, m.SwapUsed = kv["SwapTotal"], kv["SwapTotal"]-kv["SwapFree"]
	}
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		s, _ := strconv.ParseFloat(strings.Fields(string(b))[0], 64)
		m.Uptime = time.Duration(s * float64(time.Second))
	}
	var st syscall.Statfs_t
	if syscall.Statfs("/", &st) == nil {
		m.DiskTotal = st.Blocks * uint64(st.Bsize)
		m.DiskUsed = m.DiskTotal - st.Bavail*uint64(st.Bsize)
	}
	return m
}

// Active reports `systemctl is-active <unit>` ("active", "inactive", "failed", ... or "unknown").
func Active(unit string) string {
	out, _ := exec.Command("systemctl", "is-active", unit).Output() // non-zero exit just means not active
	if s := strings.TrimSpace(string(out)); s != "" {
		return s
	}
	return "unknown"
}

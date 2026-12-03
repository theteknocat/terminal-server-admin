package sample

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"tsa/internal/sys"
)

func w(t *testing.T, path, s string, appendTo bool) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	fl := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
	if appendTo {
		fl = os.O_CREATE | os.O_WRONLY | os.O_APPEND
	}
	f, err := os.OpenFile(path, fl, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(s)
	f.Close()
}

func line(st string) string {
	return `1.2.3.4 - - [11/Nov/2026:19:00:00 -0600] "GET / HTTP/1.1" ` + st + " 10 \"-\" \"-\" \"-\" \"x\"\n"
}

func TestSample(t *testing.T) {
	root := t.TempDir()
	d := Default(root)
	now := time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC)
	logp := filepath.Join(root, "/var/log/nginx/a.example.access.log")

	// fake /proc: two fpm workers, a master that doesn't count, 3 sockets (2 established on 443/80, 1 listening)
	w(t, filepath.Join(root, "proc/10/cmdline"), "php-fpm: pool www\x00", false)
	w(t, filepath.Join(root, "proc/11/cmdline"), "php-fpm: pool www\x00", false)
	w(t, filepath.Join(root, "proc/12/cmdline"), "php-fpm: master process (/etc/php-fpm.conf)\x00", false)
	w(t, filepath.Join(root, "proc/net/tcp"), "  sl  local_address rem_address st\n"+
		"   0: 0100007F:01BB 0100007F:9999 01 x\n   1: 0100007F:0050 0100007F:9998 01 x\n   2: 00000000:01BB 00000000:0000 0A x\n", false)

	w(t, logp, line("200")+line("500"), false) // backlog: must not be counted on the first run
	r, err := Run(d, now)
	if err != nil {
		t.Fatal(err)
	}
	if r.FPM != 2 || r.Conns != 2 || r.Reqs != 0 {
		t.Fatalf("first run: %+v", r)
	}

	w(t, logp, line("200")+line("502")+line("503")+"1.2.3.4 half a li", true) // partial last line waits
	r, _ = Run(d, now.Add(time.Minute))
	if r.Reqs != 3 || r.E5xx != 2 {
		t.Fatalf("second run: %+v", r)
	}

	w(t, logp, "ne\n"+line("404"), true) // the partial line completes (no status: not counted) + one more
	r, _ = Run(d, now.Add(2*time.Minute))
	if r.Reqs != 1 || r.E5xx != 0 {
		t.Fatalf("third run: %+v", r)
	}

	os.Remove(logp) // rotation: a new, smaller file is read from the start
	w(t, logp, line("500"), false)
	r, _ = Run(d, now.Add(3*time.Minute))
	if r.Reqs != 1 || r.E5xx != 1 {
		t.Fatalf("after rotation: %+v", r)
	}

	// prune: a 40-day-old file goes, yesterday's stays; today's file has 4 rows
	data := filepath.Join(root, "/var/lib/tsa")
	w(t, filepath.Join(data, "samples-20260930.jsonl"), "{}\n", false)
	w(t, filepath.Join(data, "samples-20261110.jsonl"), "{}\n", false)
	Run(d, now.Add(4*time.Minute))
	if _, err := os.Stat(filepath.Join(data, "samples-20260930.jsonl")); err == nil {
		t.Fatal("old file kept")
	}
	if _, err := os.Stat(filepath.Join(data, "samples-20261110.jsonl")); err != nil {
		t.Fatal("recent file removed")
	}
	b, _ := os.ReadFile(filepath.Join(data, "samples-20261111.jsonl"))
	if n := strings.Count(string(b), "\n"); n != 5 {
		t.Fatalf("rows today: %d", n)
	}
}

func TestInstallFixture(t *testing.T) {
	root := t.TempDir()
	var sb strings.Builder
	if err := Install(root, &sb); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, unitDir, "tsa-sample.service"))
	if err != nil || !strings.Contains(string(b), "ExecStart=/usr/local/bin/tsa --sample") {
		t.Fatalf("service: %v %q", err, b)
	}
	if err := Remove(root, &sb); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, unitDir, "tsa-sample.timer")); err == nil {
		t.Fatal("timer not removed")
	}
}

func TestTimerState(t *testing.T) {
	root := t.TempDir()
	var sb strings.Builder
	if got := TimerState(root); got != "missing" {
		t.Fatalf("empty: %q", got)
	}
	Install(root, &sb)
	if got := TimerState(root); got != "ok" {
		t.Fatalf("installed: %q", got)
	}
	tp := filepath.Join(root, unitDir, "tsa-sample.timer")
	os.WriteFile(tp, []byte("old schedule"), 0o644)
	if got := TimerState(root); got != "stale" {
		t.Fatalf("changed unit: %q", got)
	}
	Install(root, &sb) // an update rewrites it
	if got := TimerState(root); got != "ok" {
		t.Fatalf("updated: %q", got)
	}
	Remove(root, &sb)
	if got := TimerState(root); got != "off" {
		t.Fatalf("removed on purpose: %q", got)
	}
	Install(root, &sb) // an explicit install clears the marker
	if got := TimerState(root); got != "ok" {
		t.Fatalf("reinstalled: %q", got)
	}
	if !Installed(binPath) || Installed("/tmp/tsa-test") {
		t.Error("Installed")
	}
}

func TestNotable(t *testing.T) {
	var rows []Row
	base := int64(1_000_000)
	for i := 0; i < 30; i++ {
		r := Row{T: base + int64(i)*60, Mem: 200, FPM: 3, Reqs: 50}
		if i >= 5 && i < 9 { // 4 min at the worker limit
			r.FPM = 6
		}
		if i == 12 { // one bad minute
			r.E5xx, r.Reqs = 20, 60
		}
		if i == 14 || i == 15 {
			r.Mem = 60
		}
		if i == 2 {
			r.DB = -1
		}
		if i >= 26 && i < 29 {
			r.DBLck = 2
		}
		rows = append(rows, r)
	}
	rows = append(rows[:20:20], rows[25:]...) // a 5-minute hole after row 19 -> 6 min gap
	got := Notable(rows, 6, 1)
	text := ""
	for _, e := range got {
		text += e.Text + "\n"
	}
	for _, want := range []string{"php-fpm at 6/6 workers for 4 min", "20 server errors", "memory under 100 MB for 2 min (low 60 MB)", "MariaDB did not answer for 1 min", "InnoDB row-lock waits for 3 min (up to 2 at once)", "no samples for 6 min"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if len(got) != 6 {
		t.Errorf("events: %d\n%s", len(got), text)
	}
}

func TestDB(t *testing.T) {
	if r, c, l := parseDB("Innodb_row_lock_current_waits\t2\nThreads_connected\t7\nThreads_running\t3\n"); r != 3 || c != 7 || l != 2 {
		t.Fatalf("parse: %d %d %d", r, c, l)
	}
	old := dbQuery
	defer func() { dbQuery = old }()
	dbQuery = func() (int, int, int, int) { return -1, 0, 0, 0 }
	d := Default(t.TempDir())
	d.NoDB = false
	r, err := Run(d, time.Now())
	if err != nil || r.DB != -1 {
		t.Fatalf("db down not recorded: %+v %v", r, err)
	}
	if r, _ := Run(Default(t.TempDir()), time.Now()); r.DB != 0 {
		t.Fatal("fixture run queried the database")
	}
}

func init() { stubs() }

// stubs: tests must not depend on the machine they run on.
func stubs() {
	readMetrics = func() sys.Metrics {
		return sys.Metrics{CPUs: 2, Load: [3]float64{0.2, 0.2, 0.2}, MemTotal: 2 << 30, MemUsed: 512 << 20, SwapTotal: 1 << 30}
	}
	cpuWindow = time.Millisecond
	execRun = func(time.Duration, int, string, ...string) (string, error) { return "", nil }
}

func TestLevelFor(t *testing.T) {
	m := func(availMB uint64, load float64, swapPct uint64) sys.Metrics {
		return sys.Metrics{CPUs: 2, Load: [3]float64{load}, MemTotal: 2048 << 20, MemUsed: (2048 - availMB) << 20, SwapTotal: 1000 << 20, SwapUsed: swapPct * 10 << 20}
	}
	for _, c := range []struct {
		m    sys.Metrics
		want Level
	}{
		{m(1500, 0.3, 5), Relaxed},
		{m(250, 0.3, 5), Careful},  // under 300 MB free
		{m(1500, 2.5, 5), Careful}, // load over the CPU count
		{m(1500, 4.5, 5), Minimal}, // load at twice the CPUs
		{m(80, 0.3, 5), Minimal},   // almost out of memory
		{m(150, 0.3, 95), Minimal}, // swap nearly full and little memory
	} {
		if got := levelFor(c.m); got != c.want {
			t.Errorf("avail %d MB load %.1f swap %d%%: %v, want %v", c.m.MemTotal-c.m.MemUsed>>20, c.m.Load[0], c.m.SwapUsed*100/c.m.SwapTotal, got, c.want)
		}
	}
}

func fakeProc(t *testing.T, root string, pid int, comm, cmdline string, ticks, rssPages int) {
	dir := filepath.Join(root, "proc", strconv.Itoa(pid))
	w(t, filepath.Join(dir, "stat"), fmt.Sprintf("%d (%s) S 1 1 1 0 -1 0 0 0 0 0 %d 0 0 0", pid, comm, ticks), false)
	w(t, filepath.Join(dir, "statm"), fmt.Sprintf("100 %d 0 0 0 0 0", rssPages), false)
	w(t, filepath.Join(dir, "cmdline"), cmdline+"\x00", false)
}

func snapFiles(root string) []string {
	f, _ := filepath.Glob(filepath.Join(root, "var/lib/tsa/snapshots/snap-*.txt"))
	return f
}

func TestSnapshots(t *testing.T) {
	root := t.TempDir()
	d := Default(root)
	now := time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC)
	logp := filepath.Join(root, "var/log/nginx/a.example.access.log")
	fakeProc(t, root, 10, "php-fpm", "php-fpm: pool www", 5, 20000)
	fakeProc(t, root, 11, "mariadbd", "/usr/sbin/mariadbd", 5, 90000)
	w(t, filepath.Join(root, "var/log/nginx/error.log"), "2026/11/11 20:00:00 [error] boom one\n2026/11/11 20:00:01 [error] boom two\n", false)

	// squeezed server: minimal mode
	readMetrics = func() sys.Metrics {
		return sys.Metrics{CPUs: 1, Load: [3]float64{0.5}, MemTotal: 765 << 20, MemUsed: 700 << 20, SwapTotal: 1 << 30, SwapUsed: 400 << 20}
	}
	defer stubs()
	w(t, logp, line("200"), false)
	Run(d, now) // first run: records the log ends
	bad := ""
	for i := 0; i < 6; i++ {
		bad += line("500")
	}
	w(t, logp, bad+line("200"), true)
	Run(d, now.Add(time.Minute))
	files := snapFiles(root)
	if len(files) != 1 {
		t.Fatalf("snapshots after a 5xx burst: %v", files)
	}
	b, _ := os.ReadFile(files[0])
	txt := string(b)
	for _, want := range []string{"Why: ", "5xx", "Mode: minimal", "Skipped to go easy on the server: CPU per process, kernel OOM messages", "mariadbd", "6 × 500", "boom two"} {
		if !strings.Contains(txt, want) {
			t.Errorf("minimal snapshot lacks %q:\n%s", want, txt)
		}
	}
	if strings.Contains(txt, "Processes by CPU") {
		t.Error("minimal mode measured CPU")
	}
	if strings.Index(txt, "mariadbd") > strings.Index(txt, "php-fpm") {
		t.Error("processes are not sorted by memory")
	}

	// another burst two minutes later: inside the quiet gap, no second snapshot
	w(t, logp, bad, true)
	Run(d, now.Add(2*time.Minute))
	if n := len(snapFiles(root)); n != 1 {
		t.Fatalf("snapshot inside the gap: %d files", n)
	}

	// healthy server, nginx installed but gone: relaxed mode, full detail
	stubs()
	w(t, filepath.Join(root, "usr/sbin/nginx"), "", false)
	Run(d, now.Add(30*time.Minute))
	files = snapFiles(root)
	if len(files) != 2 {
		t.Fatalf("snapshot for a stopped nginx: %v", files)
	}
	b, _ = os.ReadFile(files[1])
	txt = string(b)
	for _, want := range []string{"nginx not running", "Mode: relaxed", "Processes by CPU", "Kernel memory messages"} {
		if !strings.Contains(txt, want) {
			t.Errorf("relaxed snapshot lacks %q:\n%s", want, txt)
		}
	}
	if strings.Contains(txt, "Skipped") {
		t.Error("relaxed mode skipped something")
	}
	if got := Snapshots(d, now); len(got) != 2 || !strings.Contains(got[1].Why, "nginx not running") {
		t.Errorf("Snapshots: %+v", got)
	}
	rows := Load(d, now.Add(-time.Hour))
	if ev := Notable(rows, 0, 0); !strings.Contains(fmt.Sprint(ev), "nginx not running") {
		t.Errorf("no down event: %v", ev)
	}
}

func TestTakeNow(t *testing.T) {
	root := t.TempDir()
	fakeProc(t, root, 10, "php-fpm", "php-fpm: pool www", 5, 20000)
	p, err := TakeNow(Default(root), time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), "taken by hand") || !strings.Contains(string(b), "Processes by memory") {
		t.Fatalf("snapshot: %s", b)
	}
}

func TestJournal(t *testing.T) {
	root := t.TempDir()
	var sb strings.Builder
	if did, err := SetupJournal(root, &sb); !did || err != nil {
		t.Fatalf("first run: %v %v", did, err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, journalConf)); !strings.Contains(string(b), "Storage=persistent") {
		t.Fatalf("drop-in: %s", b)
	}
	os.Remove(filepath.Join(root, journalConf)) // an explicit choice, even volatile, is left alone
	w(t, filepath.Join(root, "etc/systemd/journald.conf"), "[Journal]\nStorage=volatile\n", false)
	if JournalNeeded(root) {
		t.Fatal("overrode a chosen Storage=")
	}
	os.Remove(filepath.Join(root, "etc/systemd/journald.conf"))
	w(t, filepath.Join(root, "etc/systemd/journald.conf"), "[Journal]\n#Storage=auto\n", false) // commented = default
	if !JournalNeeded(root) {
		t.Fatal("a commented Storage= should not count")
	}
	os.MkdirAll(filepath.Join(root, "var/log/journal"), 0o755)
	if JournalNeeded(root) {
		t.Fatal("persistent journal already exists")
	}
	os.Remove(filepath.Join(root, "var/log/journal"))
	w(t, filepath.Join(root, journalOff), "", false)
	if JournalNeeded(root) {
		t.Fatal("ignored the off marker")
	}
}

func TestSlowRequests(t *testing.T) {
	root := t.TempDir()
	d := Default(root)
	now := time.Date(2026, 11, 11, 20, 0, 0, 0, time.UTC)
	logp := filepath.Join(root, "var/log/nginx/a.example.access.log")
	timed := func(st, rt string) string {
		return `1.2.3.4 - - [11/Nov/2026:19:00:00 -0600] "GET /report?id=7 HTTP/1.1" ` + st + ` 10 "-" "-" "-" "a.example" ` + rt + " 0.100\n"
	}
	w(t, logp, timed("200", "0.100"), false)
	Run(d, now)
	slow := ""
	for i := 0; i < 5; i++ {
		slow += timed("200", "3.500")
	}
	for i := 0; i < 2; i++ { // two minutes of it: the trigger needs two
		w(t, logp, slow+timed("200", "0.200"), true)
		r, _ := Run(d, now.Add(time.Duration(i+1)*time.Minute))
		if r.Slow != 5 || r.Reqs != 6 {
			t.Fatalf("minute %d: %+v", i, r)
		}
	}
	files := snapFiles(root)
	if len(files) != 1 {
		t.Fatalf("snapshots: %v", files)
	}
	b, _ := os.ReadFile(files[0])
	if !strings.Contains(string(b), "slow requests") || !strings.Contains(string(b), "5 ×   3.5 s  a.example GET /report") || strings.Contains(string(b), "id=7") {
		t.Errorf("snapshot:\n%s", b)
	}
	if ev := Notable(Load(d, now.Add(-time.Hour)), 0, 0); !strings.Contains(fmt.Sprint(ev), "10 slow requests") {
		t.Errorf("no slow event: %v", ev)
	}
}

func TestSar(t *testing.T) {
	out := "# hostname;interval;timestamp;CPU;%user;%nice;%system;%iowait;%steal;%idle\n" +
		"h;60;1000;-1;5;0;3;0.5;0.0;91\nh;60;1060;-1;5;0;3;45.0;0.0;50\nh;60;1120;-1;5;0;3;50.0;12.0;30\nh;60;1180;-1;5;0;3;40.0;15.0;40\nh;60;1240;-1;5;0;3;0.1;0.0;90\n" +
		"# hostname;interval;timestamp;pswpin/s;pswpout/s\n" +
		"h;60;1000;0.00;0.00\nh;60;1060;100.0;150.0\nh;60;1120;120.0;130.0\nh;60;1180;110.0;120.0\nh;60;1240;0.00;0.00\n"
	pts := parseSadf(out)
	if len(pts) != 5 || pts[1].IOWait != 45 || pts[2].Steal != 12 || pts[1].Swap != 250 {
		t.Fatalf("parse: %+v", pts)
	}
	text := ""
	for _, e := range SarNotable(pts) {
		text += e.Text + "\n"
	}
	for _, want := range []string{"disk I/O wait up to 50% for 3 min", "CPU steal up to 15% for 2 min", "heavy swapping, up to 250 pages/s for 3 min"} {
		if want == "CPU steal up to 15% for 2 min" {
			continue // two samples are not sustained
		}
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
	if strings.Contains(text, "steal") {
		t.Errorf("a two minute steal burst is not an event:\n%s", text)
	}

	// files: day files overlapping the window are read, parsed once per mtime
	root := t.TempDir()
	now := time.Now()
	w(t, filepath.Join(root, sarDir, fmt.Sprintf("sa%02d", now.Day())), "x", false)
	calls := 0
	execRun = func(time.Duration, int, string, ...string) (string, error) {
		calls++
		return fmt.Sprintf("# h;i;timestamp;CPU;%%user;%%nice;%%system;%%iowait;%%steal;%%idle\nh;60;%d;-1;1;0;1;7.0;0;90\n", now.Unix()-60), nil
	}
	defer stubs()
	got := LoadSar(root, now.Add(-time.Hour), now)
	if len(got) != 1 || got[0].IOWait != 7 {
		t.Fatalf("LoadSar: %+v", got)
	}
	LoadSar(root, now.Add(-time.Hour), now)
	if calls != 1 {
		t.Errorf("sadf ran %d times for an unchanged file", calls)
	}
}

func TestSarNotableAnyInterval(t *testing.T) {
	for _, step := range []int64{60, 120, 600} {
		var pts []SarPoint
		for i := int64(0); i < 30; i++ {
			p := SarPoint{T: 100000 + i*step}
			if i >= 10 && i < 13 {
				p.IOWait = 40
			}
			pts = append(pts, p)
		}
		ev := SarNotable(pts)
		if len(ev) != 1 || ev[0].Dur != time.Duration(3*step)*time.Second || ev[0].At.Unix() != 100000+9*step ||
			!strings.Contains(ev[0].Text, fmt.Sprintf("for %d min", 3*step/60)) {
			t.Errorf("every %d s: %+v", step, ev)
		}
	}
}

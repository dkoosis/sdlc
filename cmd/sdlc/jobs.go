package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The job check (sdlc-v2y3.8) tells dk the same day when one of his Mac's
// launchd jobs fails or does not fire: launchd keeps a failed job's exit
// code and nothing more, so he learned of one only by asking. It runs on
// the 15-minute loop check's job. Each bad job sends one Telegram line a
// day; a job that recovers sends nothing.

// jobPrefixes is the labels of dk's own launchd jobs.
var jobPrefixes = []string{"com.dk.", "com.mnemd.", "com.trixi.", "com.pick."}

// jobFailMarks is the text a job's own logged run holds when it failed,
// whatever its exit code.
var jobFailMarks = []string{"did not answer", " run failed: "}

// weeklyFailed starts the health log line of a weekly run that returned an
// error; spawnHealth logs "the <run> run failed: exit <code>" for any run
// that exits non-zero.
const weeklyFailed = "the weekly run failed: "

// jobGrace is how late past its period a job may fire and still be on time:
// launchd fires a job the Mac slept through on wake.
const jobGrace = 2 * time.Hour

// jobHost is how the check reaches the machine, so a test runs it over a
// fixture launchctl and sends nothing.
type jobHost struct {
	list   func(ctx context.Context) (string, error)               // launchctl list
	print  func(ctx context.Context, label string) (string, error) // launchctl print gui/<uid>/<label>
	booted func(ctx context.Context) (time.Time, error)            // when the Mac booted: launchd counts runs from then
	notify func(ctx context.Context, line string) error            // sends dk one Telegram line
	now    func() time.Time
}

// notifier is the script mnemd's nightly job sends dk Telegram through
// from the laptop, which holds no Telegram keys.
func notifier() string {
	return filepath.Join(os.Getenv("HOME"), ".local", "libexec", "mnemd", "notify-via-trixi")
}

// realJobHost reads the real launchd and sends through notifier.
func realJobHost() jobHost {
	return jobHost{
		list: func(ctx context.Context) (string, error) { return commandRaw(ctx, "launchctl", "list") },
		print: func(ctx context.Context, label string) (string, error) {
			return commandRaw(ctx, "launchctl", "print", fmt.Sprintf("gui/%d/%s", os.Getuid(), label))
		},
		booted: func(ctx context.Context) (time.Time, error) {
			out, err := command(ctx, "/usr/sbin/sysctl", "-n", "kern.boottime") // by path: launchd's PATH leaves out /usr/sbin
			if err != nil {
				return time.Time{}, err
			}
			return parseBoottime(out)
		},
		notify: func(ctx context.Context, line string) error {
			cmd := exec.CommandContext(ctx, notifier()) //nolint:gosec // a fixed path under HOME
			cmd.Stdin = strings.NewReader(line + "\n")
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("%s: %w: %s", notifier(), err, strings.TrimSpace(string(out)))
			}
			return nil
		},
		now: time.Now,
	}
}

var boottimeRe = regexp.MustCompile(`sec = (\d+)`)

// parseBoottime reads sysctl's kern.boottime, "{ sec = 1795367187, usec = 375362 } Sun Nov 22 12:06:27 2026".
func parseBoottime(s string) (time.Time, error) {
	m := boottimeRe.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}, fmt.Errorf("kern.boottime: no sec in %q", s)
	}
	sec, err := strconv.ParseInt(m[1], 10, 64)
	return time.Unix(sec, 0), err
}

// launchdJob is what launchctl print says of one job.
type launchdJob struct {
	plist, stderr string
	runs          int
	exit          string // the last exit code, "(never exited)" before the first
}

// parseLaunchdJob reads launchctl print's top-level keys; the nested
// blocks' keys of the same names are not the job's.
func parseLaunchdJob(s string) launchdJob {
	var j launchdJob
	seen := map[string]bool{}
	for line := range strings.SplitSeq(s, "\n") {
		if !strings.HasPrefix(line, "\t") || strings.HasPrefix(line, "\t\t") {
			continue
		}
		k, v, ok := strings.Cut(strings.TrimSpace(line), " = ")
		if !ok || seen[k] {
			continue
		}
		seen[k] = true
		switch k {
		case "path":
			j.plist = v
		case "stderr path":
			j.stderr = v
		case "runs":
			j.runs, _ = strconv.Atoi(v)
		case "last exit code":
			j.exit = v
		}
	}
	return j
}

// jobPeriod is how often the plist at path has the job fire, 0 when it is
// on no clock (a daemon kept alive, or one run at load).
func jobPeriod(ctx context.Context, path string) time.Duration {
	raw, err := command(ctx, "plutil", "-convert", "json", "-o", "-", path)
	if err != nil {
		return 0
	}
	var p struct {
		StartInterval         int             `json:"StartInterval"`
		StartCalendarInterval json.RawMessage `json:"StartCalendarInterval"`
	}
	if json.Unmarshal([]byte(raw), &p) != nil {
		return 0
	}
	if p.StartInterval > 0 {
		return time.Duration(p.StartInterval) * time.Second
	}
	var cals []map[string]int
	if json.Unmarshal(p.StartCalendarInterval, &cals) != nil {
		var one map[string]int
		if json.Unmarshal(p.StartCalendarInterval, &one) != nil || one == nil {
			return 0
		}
		cals = []map[string]int{one}
	}
	// several weekday dicts are one schedule: its period is the longest gap between them
	var days []int
	for _, c := range cals {
		if has(c, "Weekday") && !has(c, "Day") && !has(c, "Month") {
			days = append(days, c["Weekday"]%7)
		}
	}
	if len(days) > 1 && len(days) == len(cals) {
		slices.Sort(days)
		days = slices.Compact(days)
		gap := days[0] + 7 - days[len(days)-1]
		for i := 1; i < len(days); i++ {
			gap = max(gap, days[i]-days[i-1])
		}
		return time.Duration(gap) * 24 * time.Hour
	}
	var least time.Duration
	for _, c := range cals {
		d := time.Minute
		switch {
		case has(c, "Month"):
			d = 366 * 24 * time.Hour
		case has(c, "Day") && c["Day"] > 28: // a month without the day is skipped: Aug 31 to Oct 31 is 61 days
			d = 62 * 24 * time.Hour
		case has(c, "Day"):
			d = 31 * 24 * time.Hour
		case has(c, "Weekday"):
			d = 7 * 24 * time.Hour
		case has(c, "Hour"):
			d = 24 * time.Hour
		case has(c, "Minute"):
			d = time.Hour
		}
		if least == 0 || d < least {
			least = d
		}
	}
	return least
}

func has(m map[string]int, k string) bool { _, ok := m[k]; return ok }

// ownLine is a line the 15-minute health run prints: each sdlc job logs to
// its own file, and the 15-minute job's holds the check's own lines, which
// are not its error.
var ownLine = regexp.MustCompile(`^(com\.\S+ failing since |would tell dk: |could not tell dk: |job check: |(would: )?Stopped a |No loops stopped: |Left pid |Started the \S+ run; |would start the )`)

// lastFileLine is the last line of the file at path that is not blank and
// not the health run's own, "" with none.
func lastFileLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	last := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" && !ownLine.MatchString(l) {
			last = l
		}
	}
	return last
}

// loggedFailure is the failure line a job's newest logged run holds, and
// that run's date.
type loggedFailure struct{ why, date string }

// loggedFailures is, by launchd job, the failure lines the newest weekly
// and nightly runs logged; both are com.dk.sdlc-health's, which starts
// them. The weekly run's failure stands until a later weekly run logs,
// whatever the date: it logs under the date it starts, a Sunday 22:00,
// runs past midnight, and a Sunday the Mac is off it does not run at all.
// The nightly run's counts on its own date only, since it logs nothing when
// its nightly checks succeed with nothing to say.
func loggedFailures(now time.Time) map[string]loggedFailure {
	date, failed := map[string]string{}, map[string]loggedFailure{}
	from := map[string]string{nightlyRun: now.Format(time.DateOnly)}
	for _, l := range readLines(healthLogFile()) {
		if len(l) != 3 {
			continue
		}
		run, said := weeklyRun, l[2]
		if s, ok := strings.CutPrefix(said, nightlyLine); ok {
			run, said = nightlyRun, s
		}
		if l[0] < from[run] {
			continue
		}
		if l[0] != date[run] {
			date[run] = l[0]
			delete(failed, run)
		}
		for _, mark := range jobFailMarks {
			if _, seen := failed[run]; !seen && strings.Contains(said, mark) {
				failed[run] = loggedFailure{filepath.Base(l[1]) + ": " + said, l[0]}
			}
		}
	}
	w, n := failed[weeklyRun], failed[nightlyRun]
	switch {
	case w.why != "" && n.why != "":
		return map[string]loggedFailure{sdlcJob: {w.why + "; nightly: " + n.why, w.date}}
	case w.why != "":
		return map[string]loggedFailure{sdlcJob: w}
	case n.why != "":
		return map[string]loggedFailure{sdlcJob: {"nightly: " + n.why, n.date}}
	}
	return nil
}

// sdlcJob is the label of sdlc's one launchd job (deploy/).
const sdlcJob = "com.dk.sdlc-health"

// badJob is one job the check found failing: since is the date of the run
// that failed, "" when nothing says it.
type badJob struct{ label, why, since string }

// jobsFile holds each failing job: "<label><TAB><since><TAB><sent><TAB><why>",
// since the date of its failed run, else the date it was first found failing, sent the date dk was last told.
func jobsFile() string { return filepath.Join(stateDir(), "health", "jobs.tsv") }

// jobs checks each of dk's launchd jobs, tells dk of each newly failing
// one through host.notify once a day, and keeps what it found for the banner.
func (h Health) jobs(ctx context.Context, out io.Writer, host jobHost) error {
	list, err := host.list(ctx)
	if err != nil {
		return err
	}
	now := host.now()
	booted, err := host.booted(ctx)
	if err != nil {
		booted = now // unread, no job is late
		_ = write(out, "could not read the boot time, so a job that never fired is not reported: "+err.Error()+"\n")
	}
	logged := loggedFailures(now)
	var bad []badJob
	for line := range strings.SplitSeq(list, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || !hasJobPrefix(f[2]) {
			continue
		}
		label := f[2]
		raw, err := host.print(ctx, label)
		if err != nil {
			continue // unloaded between the list and the print
		}
		j := parseLaunchdJob(raw)
		switch period := jobPeriod(ctx, j.plist); {
		case j.exit != "" && j.exit != "0" && !strings.HasPrefix(j.exit, "("):
			why, since := "exit "+j.exit, ""
			if l := lastFileLine(j.stderr); l != "" {
				why += ": " + l
			}
			// the failed run's last write, when it is less than a period, less
			// the grace, ago (after boot for a job on no clock): a run that wrote
			// nothing leaves the run before's write, a period or more back
			after := booted
			if window := period - jobGrace; window > 0 {
				after = now.Add(-window)
			} else if period > 0 {
				after = now.Add(-period / 2)
			}
			if st, err := os.Stat(j.stderr); err == nil && st.ModTime().After(after) {
				since = st.ModTime().Format(time.DateOnly)
			}
			bad = append(bad, badJob{label, why, since})
		case logged[label].why != "":
			bad = append(bad, badJob{label, logged[label].why, logged[label].date})
		case j.runs == 0 && period > 0:
			from := booted
			if st, err := os.Stat(j.plist); err == nil && st.ModTime().After(from) {
				from = st.ModTime()
			}
			if now.Sub(from) > period+jobGrace {
				bad = append(bad, badJob{label: label, why: fmt.Sprintf("has not fired since %s, though due every %s", from.Format("01-02 15:04"), period)})
			}
		}
	}
	return h.tell(ctx, out, host, now, bad)
}

func hasJobPrefix(label string) bool {
	for _, p := range jobPrefixes {
		if strings.HasPrefix(label, p) {
			return true
		}
	}
	return false
}

// tell sends dk each bad job's line once per job per day and records them;
// a job no longer bad is dropped and sends nothing.
func (h Health) tell(ctx context.Context, out io.Writer, host jobHost, now time.Time, bad []badJob) error {
	was := map[string][]string{}
	for _, l := range readLines(jobsFile()) {
		if len(l) == 4 {
			was[l[0]] = l
		}
	}
	today := now.Format(time.DateOnly)
	var keep [][]string
	for _, b := range bad {
		since, sent := today, ""
		if l, ok := was[b.label]; ok {
			since, sent = l[1], l[2]
		}
		if b.since != "" && b.since < since { // the failed run's date, not the day the check first saw it
			since = b.since
		}
		line := fmt.Sprintf("%s failing since %s: %s", b.label, since, b.why)
		if h.DryRun {
			_ = write(out, "would tell dk: "+line+"\n")
			continue
		}
		_ = write(out, line+"\n")
		if sent != today {
			if err := host.notify(ctx, line); err != nil {
				_ = write(out, "could not tell dk: "+err.Error()+"\n")
			} else {
				sent = today
			}
		}
		keep = append(keep, []string{b.label, since, sent, strings.ReplaceAll(b.why, "\t", " ")})
	}
	if h.DryRun {
		return nil
	}
	return writeLines(jobsFile(), keep)
}

// jobNotes is the banner's lines on failing jobs, one a job, as dk's
// Telegram line says it.
func jobNotes() [][2]string {
	var notes [][2]string
	for _, l := range readLines(jobsFile()) {
		if len(l) == 4 {
			notes = append(notes, [2]string{fmt.Sprintf("%s failing since %s: %s", l[0], l[1], l[3])})
		}
	}
	return notes
}

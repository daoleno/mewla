package downtime

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestStartFindsAnUnsealedMarkAndStopSealsIt(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 1, 6, 47, 20, 0, time.UTC)
	// A daemon that was killed: its mark was renewed and never sealed.
	writeMark(t, dir, Mark{PID: 999999, StartedAt: at.Add(-time.Hour), AliveAt: at, Unit: "tmux-spawn-x.scope", BootID: BootID()})
	back := at.Add(113 * time.Minute)
	asked := false
	keeper, outage, err := Start(dir, back, func(previous Mark, found Outage) Outage {
		asked = previous.Unit == "tmux-spawn-x.scope"
		found.Cause = "said by the journal"
		return found
	})
	if err != nil {
		t.Fatal(err)
	}
	if outage == nil || !outage.From.Equal(at) || !outage.To.Equal(back) || !asked || outage.Cause != "said by the journal" {
		t.Fatalf("outage = %+v asked=%v", outage, asked)
	}
	keeper.Stop()
	// It stopped on purpose: the next start finds no outage.
	keeper, outage, err = Start(dir, back.Add(time.Minute), nil)
	if err != nil || outage != nil {
		t.Fatalf("after a clean stop: outage=%+v err=%v", outage, err)
	}
	keeper.Stop()
}

func TestStartWithoutAMarkIsNoOutage(t *testing.T) {
	keeper, outage, err := Start(t.TempDir(), time.Now(), nil)
	if err != nil || outage != nil {
		t.Fatalf("outage=%+v err=%v", outage, err)
	}
	keeper.Stop()
}

func TestAnotherBootIsARestartNotACrash(t *testing.T) {
	if BootID() == "" {
		t.Skip("no boot id here")
	}
	dir := t.TempDir()
	at := time.Now().Add(-time.Hour).UTC()
	writeMark(t, dir, Mark{PID: 999999, AliveAt: at, BootID: "another-boot"})
	keeper, outage, err := Start(dir, time.Now(), func(Mark, Outage) Outage { t.Fatal("asked the journal about a reboot"); return Outage{} })
	if err != nil {
		t.Fatal(err)
	}
	defer keeper.Stop()
	if outage == nil || !outage.Rebooted || !strings.HasSuffix(outage.Summary(time.UTC), ": the computer restarted.") {
		t.Fatalf("outage = %+v", outage)
	}
}

// The journal of 12-01 06:47 (Manjaro): the kernel killed one Chrome in the
// tmux pane's scope that held the dev daemon; systemd stopped the scope.
func TestExplainTheOOMOf1201(t *testing.T) {
	kernel := journalLines(
		map[string]any{"MESSAGE": "oom-kill:constraint=CONSTRAINT_NONE,nodemask=(null),cpuset=user.slice,mems_allowed=0,global_oom,task_memcg=/user.slice/user-1000.slice/user@1000.service/tmux-spawn-970af569.scope,task=chrome,pid=1949895,uid=1000"},
		map[string]any{"MESSAGE": "oom-kill:constraint=CONSTRAINT_NONE,global_oom,task_memcg=/user.slice/user-1000.slice/user@1000.service/app.slice/other.service,task=qemu,pid=5,uid=1000"},
		map[string]any{"MESSAGE": "Out of memory: Killed process 1949895 (chrome) total-vm:1462226996kB, anon-rss:21216kB"},
		map[string]any{"MESSAGE": []int{1, 2}}, // a binary message
	)
	unit := journalLines(
		map[string]any{"MESSAGE": "tmux-spawn-970af569.scope: The kernel OOM killer killed some processes in this unit.", "MESSAGE_ID": "fe6faa94e7774663a0da52717891d8ef"},
		map[string]any{"MESSAGE": "tmux-spawn-970af569.scope: Failed with result 'oom-kill'.", "UNIT_RESULT": "oom-kill"},
	)
	at := time.Date(2026, 12, 1, 6, 47, 20, 0, time.FixedZone("CST", 8*3600))
	got := explain(Outage{From: at, To: at.Add(113 * time.Minute), PID: 2572686, Unit: "tmux-spawn-970af569.scope"}, 2572686, kernel, unit)
	if len(got.Killed) != 2 || got.Killed[0] != "chrome (pid 1949895)" {
		t.Fatalf("killed = %v", got.Killed)
	}
	want := "Mewla was down 06:47–08:40 (1 h 53 min): out of memory: the kernel killed chrome (pid 1949895) in Mewla's systemd unit tmux-spawn-970af569.scope, and systemd stopped the whole unit."
	if summary := got.Summary(at.Location()); summary != want {
		t.Fatalf("summary:\n%s\nwant\n%s", summary, want)
	}
	// The daemon itself the victim.
	self := explain(Outage{PID: 1949895}, 1949895, kernel, nil)
	if self.Cause != "out of memory: the kernel killed Mewla itself" {
		t.Fatal(self.Cause)
	}
	// Nothing in the journal.
	if none := explain(Outage{}, 1, nil, nil); none.Cause != "" || len(none.Killed) != 0 {
		t.Fatalf("%+v", none)
	}
}

func writeMark(t *testing.T, dir string, mark Mark) {
	t.Helper()
	raw, _ := json.Marshal(mark)
	if err := os.MkdirAll(dir+"/run", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(dir), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func journalLines(records ...map[string]any) []byte {
	var lines []string
	for _, record := range records {
		raw, _ := json.Marshal(record)
		lines = append(lines, string(raw))
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

// A daemon that restarts again before telling (a dev reload inside the wait)
// still has the outage to tell; once told it is gone.
func TestOutageStaysPendingUntilTold(t *testing.T) {
	dir := t.TempDir()
	at := time.Now().Add(-time.Hour).UTC()
	writeMark(t, dir, Mark{PID: 999999, AliveAt: at, BootID: BootID()})
	keeper, outage, err := Start(dir, time.Now().UTC(), nil)
	if err != nil || outage == nil {
		t.Fatalf("outage=%+v err=%v", outage, err)
	}
	keeper.Stop() // the reload: a clean stop before telling
	keeper, again, err := Start(dir, time.Now().UTC(), nil)
	if err != nil || again != nil {
		t.Fatalf("a clean stop is no new outage: %+v %v", again, err)
	}
	defer keeper.Stop()
	pending := Pending(dir)
	if len(pending) != 1 || !pending[0].From.Equal(at) {
		t.Fatalf("pending = %+v", pending)
	}
	if err := Told(dir, pending[0]); err != nil || len(Pending(dir)) != 0 {
		t.Fatalf("after telling: %+v %v", Pending(dir), err)
	}
}

package batch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"conv/convert"
)

// fake is a Converter that sleeps, fails for inputs containing "bad", and
// returns ErrExists for inputs containing "exists". It records the most
// conversions it saw running at once.
type fake struct {
	delay   time.Duration
	running atomic.Int32
	peak    atomic.Int32
	mu      sync.Mutex
	calls   []string
}

func (f *fake) Convert(ctx context.Context, in, out string, opts convert.Options) error {
	n := f.running.Add(1)
	defer f.running.Add(-1)
	for {
		p := f.peak.Load()
		if n <= p || f.peak.CompareAndSwap(p, n) {
			break
		}
	}
	f.mu.Lock()
	f.calls = append(f.calls, in)
	f.mu.Unlock()
	switch {
	case strings.Contains(in, "exists") && !opts.Overwrite:
		return convert.ErrExists
	case strings.Contains(in, "bad"):
		return errors.New("boom")
	}
	select {
	case <-time.After(f.delay):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func jobsNamed(names ...string) []Job {
	var jobs []Job
	for _, n := range names {
		jobs = append(jobs, Job{In: n, Out: n + ".out"})
	}
	return jobs
}

func numbered(n int) []Job {
	var names []string
	for i := range n {
		names = append(names, fmt.Sprintf("f%d", i))
	}
	return jobsNamed(names...)
}

// collect drains events and checks the invariants every run must keep.
func collect(t *testing.T, jobs []Job, events <-chan Event) (final map[int]Event, last Progress) {
	t.Helper()
	final = map[int]Event{}
	started := map[int]bool{}
	prev := 0
	for e := range events {
		if e.Job != jobs[e.Index] {
			t.Errorf("event job %v does not match index %d", e.Job, e.Index)
		}
		if _, dup := final[e.Index]; dup {
			t.Errorf("job %d got an event after its final one: %v", e.Index, e.Kind)
		}
		if e.Kind == Started {
			if started[e.Index] {
				t.Errorf("job %d started twice", e.Index)
			}
			started[e.Index] = true
		} else {
			final[e.Index] = e
		}
		if f := e.Progress.Finished(); f < prev {
			t.Errorf("progress went backwards: %d after %d", f, prev)
		} else {
			prev = f
		}
		last = e.Progress
	}
	if len(final) != len(jobs) {
		t.Errorf("%d of %d jobs got a final event", len(final), len(jobs))
	}
	if len(jobs) > 0 && (last.Finished() != last.Total || last.Running != 0) {
		t.Errorf("last progress = %+v", last)
	}
	return final, last
}

func TestRunLimitsWorkers(t *testing.T) {
	f := &fake{delay: 20 * time.Millisecond}
	jobs := numbered(20)
	_, last := collect(t, jobs, Run(context.Background(), f, jobs, Options{Workers: 3}))
	if last.Done != 20 {
		t.Errorf("progress = %+v", last)
	}
	if p := f.peak.Load(); p != 3 {
		t.Errorf("peak concurrency = %d, want 3", p)
	}
}

func TestRunReportsFailuresAndKeepsGoing(t *testing.T) {
	f := &fake{}
	jobs := jobsNamed("a", "bad1", "b", "exists", "bad2", "c")
	final, last := collect(t, jobs, Run(context.Background(), f, jobs, Options{Workers: 2}))
	if last.Done != 3 || last.Failed != 2 || last.Skipped != 1 {
		t.Errorf("progress = %+v", last)
	}
	if e := final[1]; e.Kind != Failed || e.Err == nil || e.Err.Error() != "boom" {
		t.Errorf("bad1: %+v", e)
	}
	if e := final[3]; e.Kind != Skipped || !errors.Is(e.Err, convert.ErrExists) {
		t.Errorf("exists: %+v", e)
	}
}

func TestRunOverwrite(t *testing.T) {
	jobs := jobsNamed("exists")
	final, _ := collect(t, jobs, Run(context.Background(), &fake{}, jobs, Options{Overwrite: true}))
	if final[0].Kind != Done {
		t.Errorf("with Overwrite: %+v", final[0])
	}
}

func TestRunFailFast(t *testing.T) {
	f := &fake{delay: 10 * time.Millisecond}
	jobs := append(jobsNamed("bad"), numbered(30)...)
	final, last := collect(t, jobs, Run(context.Background(), f, jobs, Options{Workers: 2, FailFast: true}))
	if last.Failed < 1 || last.Skipped == 0 || last.Done > 5 {
		t.Errorf("progress = %+v", last)
	}
	for _, e := range final {
		if e.Kind == Skipped && !errors.Is(e.Err, ErrStopped) {
			t.Errorf("skip reason = %v, want ErrStopped", e.Err)
		}
	}
}

func TestRunCancel(t *testing.T) {
	f := &fake{delay: time.Hour}
	jobs := numbered(10)
	ctx, cancel := context.WithCancel(context.Background())
	events := Run(ctx, f, jobs, Options{Workers: 2})
	time.AfterFunc(20*time.Millisecond, cancel)

	done := make(chan struct{})
	var last Progress
	go func() {
		defer close(done)
		_, last = collect(t, jobs, events)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
	if last.Failed != 2 || last.Skipped != 8 {
		t.Errorf("progress = %+v, want the 2 running failed and 8 skipped", last)
	}
	if n := len(f.calls); n != 2 {
		t.Errorf("%d conversions started, want 2", n)
	}
}

func TestRunNoJobs(t *testing.T) {
	for range Run(context.Background(), &fake{}, nil, Options{}) {
		t.Error("no events expected")
	}
}

// TestRunEndToEnd converts real data files with the default registry, which
// needs no external tools.
func TestRunEndToEnd(t *testing.T) {
	dir := tree(t)
	for i := range 12 {
		p := filepath.Join(dir, "in", fmt.Sprintf("sub%d", i%3), fmt.Sprintf("f%d.json", i))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, fmt.Appendf(nil, `{"num": %d}`, i), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	reg := convert.Default()
	out := filepath.Join(dir, "out")
	jobs, _, err := Plan(Spec{Inputs: []string{filepath.Join(dir, "in")}, To: "yaml", Recursive: true, OutDir: out}, reg)
	if err != nil {
		t.Fatal(err)
	}
	_, last := collect(t, jobs, Run(context.Background(), reg, jobs, Options{Workers: 4}))
	if last.Done != 12 {
		t.Fatalf("progress = %+v", last)
	}
	got, err := os.ReadFile(filepath.Join(out, "sub1", "f4.yaml"))
	if err != nil || !strings.Contains(string(got), "num: 4") {
		t.Errorf("f4.yaml = %q, %v", got, err)
	}

	// A second run without Overwrite skips everything.
	_, last = collect(t, jobs, Run(context.Background(), reg, jobs, Options{}))
	if last.Skipped != 12 {
		t.Errorf("rerun progress = %+v", last)
	}
}

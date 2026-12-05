package batch

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"time"

	"conv/convert"
)

// Converter converts one file. *convert.Registry implements it.
type Converter interface {
	Convert(ctx context.Context, inPath, outPath string, opts convert.Options) error
}

// Options control Run.
type Options struct {
	// Workers is how many conversions run at once. Zero means one per CPU.
	Workers int
	// Overwrite replaces existing output files. Without it they are skipped.
	Overwrite bool
	// FailFast stops the batch at the first failure: running jobs are
	// cancelled and the rest are skipped.
	FailFast bool
}

// Kind says what happened to a job.
type Kind int

const (
	// Started: a worker began converting the job.
	Started Kind = iota
	// Done: the output was written.
	Done
	// Failed: the conversion returned an error (in Event.Err).
	Failed
	// Skipped: the job did not run, because its output exists and
	// Overwrite is off, or because the batch was cancelled or stopped
	// before it started. Event.Err says which.
	Skipped
)

func (k Kind) String() string {
	switch k {
	case Started:
		return "started"
	case Done:
		return "done"
	case Failed:
		return "failed"
	case Skipped:
		return "skipped"
	}
	return "unknown"
}

// ErrStopped is the reason jobs are skipped after a failure with FailFast.
var ErrStopped = errors.New("batch stopped after a failure")

// Event reports one step of one job.
type Event struct {
	Kind Kind
	Job  Job
	// Index is the job's position in the slice passed to Run.
	Index int
	// Err is set for Failed and Skipped.
	Err error
	// Elapsed is how long the conversion took, for Done and Failed.
	Elapsed time.Duration
	// Progress counts the batch as of this event.
	Progress Progress
}

// Progress counts finished jobs. Done+Failed+Skipped == Total once the
// batch is over.
type Progress struct {
	Total, Running, Done, Failed, Skipped int
}

// Finished is the number of jobs that have a final result.
func (p Progress) Finished() int { return p.Done + p.Failed + p.Skipped }

// Run converts jobs on a pool of worker goroutines and returns a channel of
// events. Each job gets at most one Started event and then exactly one final
// event (Done, Failed or Skipped); the channel is closed after the last one.
// Events are sent in the order their Progress counts describe.
//
// The caller must read the channel until it is closed; workers wait while it
// is full. To stop early, cancel ctx: running conversions are killed (their
// partial output removed) and the remaining jobs are reported as Skipped.
func Run(ctx context.Context, c Converter, jobs []Job, opts Options) <-chan Event {
	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	workers = max(1, min(workers, len(jobs)))
	events := make(chan Event, workers)

	go func() {
		defer close(events)
		ctx, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)

		var mu sync.Mutex
		prog := Progress{Total: len(jobs)}
		// emit updates the counts and sends e. wasRunning says whether the
		// job had a Started event, so a final event takes it off Running.
		emit := func(e Event, wasRunning bool) {
			mu.Lock()
			defer mu.Unlock()
			if wasRunning {
				prog.Running--
			}
			switch e.Kind {
			case Started:
				prog.Running++
			case Done:
				prog.Done++
			case Failed:
				prog.Failed++
			case Skipped:
				prog.Skipped++
			}
			e.Progress = prog
			// Sending under the lock keeps events in Progress order.
			events <- e
		}

		queue := make(chan int)
		go func() {
			defer close(queue)
			for i := range jobs {
				queue <- i
			}
		}()

		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				for i := range queue {
					job := jobs[i]
					if ctx.Err() != nil {
						emit(Event{Kind: Skipped, Job: job, Index: i, Err: context.Cause(ctx)}, false)
						continue
					}
					emit(Event{Kind: Started, Job: job, Index: i}, false)
					start := time.Now()
					err := c.Convert(ctx, job.In, job.Out, convert.Options{Overwrite: opts.Overwrite})
					e := Event{Job: job, Index: i, Err: err, Elapsed: time.Since(start)}
					switch {
					case err == nil:
						e.Kind = Done
					case errors.Is(err, convert.ErrExists):
						// The output was already there: nothing was converted.
						e.Kind = Skipped
					default:
						e.Kind = Failed
						if opts.FailFast {
							cancel(ErrStopped)
						}
					}
					emit(e, true)
				}
			})
		}
		wg.Wait()
	}()
	return events
}

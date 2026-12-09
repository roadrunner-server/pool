package pool

import (
	"context"
	"os/exec"
	"time"

	"log/slog"

	"github.com/roadrunner-server/errors"
	"github.com/roadrunner-server/events"
	"github.com/roadrunner-server/pool/v2/worker"
	"golang.org/x/sync/errgroup"
)

// Factory is responsible for wrapping given command into tasks WorkerProcess.
type Factory interface {
	// SpawnWorkerWithContext creates a new WorkerProcess process based on given command with context.
	// Process must not be started.
	SpawnWorkerWithContext(context.Context, *exec.Cmd, ...worker.Options) (*worker.Process, error)
	// Close the factory and underlying connections.
	Close() error
}

// NewPoolAllocator initializes allocator of the workers.
func NewPoolAllocator(ctx context.Context, timeout time.Duration, maxExecs uint64, factory Factory, cmd Command, command []string, log *slog.Logger, opts ...worker.Options) func() (*worker.Process, error) {
	workerOpts := make([]worker.Options, 0, 2+len(opts))
	workerOpts = append(workerOpts, worker.WithLog(log), worker.WithMaxExecs(maxExecs))
	workerOpts = append(workerOpts, opts...)

	return func() (*worker.Process, error) {
		ctxT, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()

		w, err := factory.SpawnWorkerWithContext(ctxT, cmd(command), workerOpts...)
		if err != nil {
			// context deadline
			if errors.Is(errors.TimeOut, err) {
				return nil, errors.Str("failed to spawn a worker, possible reasons: https://docs.roadrunner.dev/error-codes/allocate-timeout")
			}
			return nil, err
		}

		// wrap sync worker
		log.Debug("worker is allocated", "pid", w.Pid(), "max_execs", w.MaxExecs(), "internal_event_name", events.EventWorkerConstruct.String())
		return w, nil
	}
}

// AllocateParallel allocates the requested number of workers concurrently. On any failure the
// already spawned workers are killed and an error is returned.
func AllocateParallel(numWorkers uint64, allocator func() (*worker.Process, error)) ([]*worker.Process, error) {
	const op = errors.Op("static_pool_allocate_workers")

	workers := make([]*worker.Process, numWorkers)
	eg := new(errgroup.Group)

	for i := range numWorkers {
		eg.Go(func() error {
			w, err := allocator()
			if err != nil {
				return errors.E(op, errors.WorkerAllocate, err)
			}

			workers[i] = w
			return nil
		})
	}

	err := eg.Wait()
	if err != nil {
		for j := range workers {
			if workers[j] != nil {
				go func() {
					_ = workers[j].Wait()
				}()

				_ = workers[j].Kill()
			}
		}
		return nil, err
	}

	return workers, nil
}

package static_pool

import (
	"log/slog"
)

type Options func(p *Pool)

func WithLogger(logger *slog.Logger) Options {
	return func(p *Pool) {
		p.log = logger
	}
}

// WithStderrLogger sets a dedicated logger for worker stderr output.
// When unset or nil, stderr output uses the pool logger.
func WithStderrLogger(logger *slog.Logger) Options {
	return func(p *Pool) {
		p.stderrLog = logger
	}
}

func WithQueueSize(l uint64) Options {
	return func(p *Pool) {
		p.maxQueueSize.Store(l)
	}
}

func WithNumWorkers(l uint64) Options {
	return func(p *Pool) {
		p.cfg.NumWorkers = l
	}
}

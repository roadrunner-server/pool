package worker

import (
	"context"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/roadrunner-server/pool/v2/fsm"
	"github.com/roadrunner-server/pool/v2/payload"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_OnStarted(t *testing.T) {
	cmd := exec.Command("php", "tests/client.php", "broken", "pipes")
	assert.Nil(t, cmd.Start())

	w, err := InitBaseWorker(cmd)
	assert.Nil(t, w)
	assert.NotNil(t, err)

	assert.Equal(t, "can't attach to running process", err.Error())
}

func Test_NotStarted_String(t *testing.T) {
	cmd := exec.Command("php", "tests/client.php", "echo", "pipes")

	w, _ := InitBaseWorker(cmd)
	assert.Contains(t, w.String(), "php tests/client.php echo pipes")
	assert.Contains(t, w.String(), "inactive")
	assert.Contains(t, w.String(), "num_execs: 0")
}

func Test_NotStarted_Exec(t *testing.T) {
	cmd := exec.Command("php", "tests/client.php", "echo", "pipes")

	w, err := InitBaseWorker(cmd)
	require.NoError(t, err)

	_, err = w.Exec(t.Context(), &payload.Payload{
		Body: []byte("hello"),
	})

	assert.Error(t, err)
	assert.Contains(t, err.Error(), "Process is not ready (inactive)")
}

type logEntry struct {
	level slog.Level
	msg   string
}

type testLogHandler struct {
	mu      sync.Mutex
	entries []logEntry
}

func (h *testLogHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *testLogHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries = append(h.entries, logEntry{level: r.Level, msg: r.Message})
	return nil
}

func (h *testLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *testLogHandler) WithGroup(string) slog.Handler { return h }

func (h *testLogHandler) hasMessage(substr string, level slog.Level) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, entry := range h.entries {
		if entry.level == level && strings.Contains(entry.msg, substr) {
			return true
		}
	}
	return false
}

func (h *testLogHandler) hasAnyMessage(substr string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, entry := range h.entries {
		if strings.Contains(entry.msg, substr) {
			return true
		}
	}
	return false
}

func Test_StderrLogRouting(t *testing.T) {
	const stderrLine = "worker-stderr-line"
	const fsmDebugMsg = "transition info, this is not an error"

	cases := []struct {
		name              string
		useStderrLog      bool
		nilStderrLog      bool
		expectInStderrLog bool
	}{
		{
			name:              "dedicated stderr logger",
			useStderrLog:      true,
			expectInStderrLog: true,
		},
		{
			name:              "fallback when stderr logger omitted",
			useStderrLog:      false,
			expectInStderrLog: false,
		},
		{
			name:              "fallback when stderr logger is nil",
			useStderrLog:      true,
			nilStderrLog:      true,
			expectInStderrLog: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mainHandler := &testLogHandler{}
			mainLog := slog.New(mainHandler)

			stderrHandler := &testLogHandler{}
			stderrLog := slog.New(stderrHandler)

			opts := []Options{WithLog(mainLog)}
			if tc.useStderrLog {
				if tc.nilStderrLog {
					opts = append(opts, WithStderrLog(nil))
				} else {
					opts = append(opts, WithStderrLog(stderrLog))
				}
			}

			// Keep PHP open via stdin until stderr is observed so cmd.Wait does not close StderrPipe early.
			cmd := exec.Command("php", "-r", `fwrite(STDERR, "worker-stderr-line\n"); stream_get_contents(STDIN);`)
			stdin, err := cmd.StdinPipe()
			require.NoError(t, err)

			w, err := InitBaseWorker(cmd, opts...)
			require.NoError(t, err)
			require.NoError(t, w.Start())

			waitOnce := sync.OnceValue(w.Wait)
			t.Cleanup(func() {
				_ = stdin.Close()
				_ = waitOnce()
			})

			// Trigger a deterministic FSM debug log on w.log to verify internal logs stay on mainLog.
			w.State().Transition(fsm.StateWorking)

			if tc.expectInStderrLog {
				require.Eventually(t, func() bool {
					return stderrHandler.hasMessage(stderrLine, slog.LevelInfo)
				}, 5*time.Second, 10*time.Millisecond)
			} else {
				require.Eventually(t, func() bool {
					return mainHandler.hasMessage(stderrLine, slog.LevelInfo)
				}, 5*time.Second, 10*time.Millisecond)
			}

			require.NoError(t, stdin.Close())
			require.NoError(t, waitOnce())

			assert.True(t, mainHandler.hasMessage(fsmDebugMsg, slog.LevelDebug))
			assert.False(t, stderrHandler.hasAnyMessage(fsmDebugMsg))

			if tc.expectInStderrLog {
				assert.False(t, mainHandler.hasAnyMessage(stderrLine))
			} else {
				assert.False(t, stderrHandler.hasAnyMessage(stderrLine))
			}
		})
	}
}

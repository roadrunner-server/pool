package static_pool

import (
	"context"
	l "log"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/roadrunner-server/errors"
	"github.com/roadrunner-server/pool/v2/fsm"
	"github.com/roadrunner-server/pool/v2/ipc/pipe"
	"github.com/roadrunner-server/pool/v2/payload"
	"github.com/roadrunner-server/pool/v2/pool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testCfg = &pool.Config{
	NumWorkers:      uint64(runtime.NumCPU()),
	AllocateTimeout: time.Second * 500,
	DestroyTimeout:  time.Second * 500,
}

func Test_NewPool(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg,
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	r, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello"), Context: nil}, make(chan struct{}))
	require.NoError(t, err)
	resp := <-r
	assert.Equal(t, []byte("hello"), resp.Body())

	t.Cleanup(func() { p.Destroy(t.Context()) })
}

func Test_MaxWorkers(t *testing.T) {
	dynAllCfg := &pool.Config{
		NumWorkers:      501,
		AllocateTimeout: time.Second * 5,
		DestroyTimeout:  time.Second,
	}

	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd {
			return exec.Command("php", "../../tests/sleep-ttl.php")
		},
		pipe.NewPipeFactory(slog.Default()),
		dynAllCfg,
		slog.Default(),
	)
	assert.Error(t, err)
	assert.Nil(t, p)
}

func Test_NewPoolAddRemoveWorkers(t *testing.T) {
	testCfg2 := &pool.Config{
		NumWorkers:      1,
		AllocateTimeout: time.Second * 500,
		DestroyTimeout:  time.Second * 500,
	}

	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg2,
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	r, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello"), Context: nil}, make(chan struct{}))
	assert.NoError(t, err)

	resp := <-r
	assert.Equal(t, []byte("hello"), resp.Body())

	for range 100 {
		err = p.AddWorker()
		assert.NoError(t, err)
	}

	err = p.AddWorker()
	assert.NoError(t, err)

	err = p.RemoveWorker(t.Context())
	assert.NoError(t, err)

	err = p.RemoveWorker(t.Context())
	assert.NoError(t, err)
	t.Cleanup(func() { p.Destroy(t.Context()) })
}

func Test_StaticPool_NilFactory(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		nil,
		testCfg,
		slog.Default(),
	)
	assert.Error(t, err)
	assert.Nil(t, p)
}

func Test_StaticPool_NilConfig(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		nil,
		slog.Default(),
	)
	assert.Error(t, err)
	assert.Nil(t, p)
}

func Test_StaticPool_ImmediateDestroy(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg,
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)
	_, _ = p.Exec(t.Context(), &payload.Payload{Body: []byte("hello"), Context: nil}, make(chan struct{}))

	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

func Test_StaticPool_RemoveWorker(t *testing.T) {
	testCfg2 := &pool.Config{
		NumWorkers:      5,
		AllocateTimeout: time.Second * 5,
		DestroyTimeout:  time.Second * 5,
	}

	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg2,
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	_, err = p.Exec(t.Context(), &payload.Payload{Body: []byte("hello"), Context: nil}, make(chan struct{}))
	assert.NoError(t, err)

	wrks := p.Workers()
	for range wrks {
		assert.NoError(t, p.RemoveWorker(t.Context()))
	}

	// 1 worker should be in the pool
	_, err = p.Exec(t.Context(), &payload.Payload{Body: []byte("hello"), Context: nil}, make(chan struct{}))
	assert.NoError(t, err)

	err = p.AddWorker()
	assert.NoError(t, err)

	_, err = p.Exec(t.Context(), &payload.Payload{Body: []byte("hello"), Context: nil}, make(chan struct{}))
	assert.NoError(t, err)

	// after removing all workers, we should have 1 worker + 1 we added
	assert.Len(t, p.Workers(), 2)
	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

func Test_Pool_Reallocate(t *testing.T) {
	testCfg2 := &pool.Config{
		NumWorkers:      1,
		AllocateTimeout: time.Second * 500,
		DestroyTimeout:  time.Second * 500,
	}

	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg2,
		slog.Default(),
	)
	require.NoError(t, err)
	require.NotNil(t, p)

	wg := sync.WaitGroup{}
	require.NoError(t, os.Rename("../../tests/client.php", "../../tests/client.bak"))

	wg.Go(func() {
		for range 50 {
			time.Sleep(time.Millisecond * 100)
			_, errResp := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello"), Context: nil}, make(chan struct{}))
			require.NoError(t, errResp)
		}
	})

	_ = p.Workers()[0].Kill()

	time.Sleep(time.Second * 5)
	require.NoError(t, os.Rename("../../tests/client.bak", "../../tests/client.php"))

	wg.Wait()

	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

func Test_NewPoolReset(t *testing.T) {
	testCfg2 := &pool.Config{
		NumWorkers:      1,
		AllocateTimeout: time.Second * 500,
		DestroyTimeout:  time.Second * 500,
	}

	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg2,
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	w := p.Workers()
	if len(w) == 0 {
		t.Fatal("should be workers inside")
	}
	pid := w[0].Pid()

	pldd, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello"), Context: nil}, make(chan struct{}))
	require.NoError(t, err)
	pld := <-pldd
	require.NotNil(t, pld.Body())

	wg := &sync.WaitGroup{}
	wg.Go(func() {
		for range 100 {
			time.Sleep(time.Millisecond * 10)
			pldG, errG := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello"), Context: nil}, make(chan struct{}))
			require.NoError(t, errG)
			pldGG := <-pldG
			require.NotNil(t, pldGG.Body())
		}
	})

	require.NoError(t, p.Reset(t.Context()))
	pldd, err = p.Exec(t.Context(), &payload.Payload{Body: []byte("hello"), Context: nil}, make(chan struct{}))
	require.NoError(t, err)
	pld = <-pldd
	require.NotNil(t, pld.Body())

	w2 := p.Workers()
	if len(w2) == 0 {
		t.Fatal("should be workers inside")
	}

	require.NotEqual(t, pid, w2[0].Pid())
	wg.Wait()
	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

func Test_StaticPool_Invalid(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/invalid.php") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg,
		slog.Default(),
	)

	assert.Nil(t, p)
	assert.Error(t, err)
}

func Test_ConfigNoErrorInitDefaults(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			AllocateTimeout: time.Second,
			DestroyTimeout:  time.Second,
		},
		slog.Default(),
	)

	assert.NotNil(t, p)
	assert.NoError(t, err)
	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

func Test_StaticPool_QueueSizeLimit(t *testing.T) {
	testCfg2 := &pool.Config{
		NumWorkers:      1,
		AllocateTimeout: time.Second * 500,
		DestroyTimeout:  time.Second * 500,
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second*500)
	defer cancel()

	p, err := NewPool(
		ctx,
		// sleep for 10 seconds
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/sleep-ttl.php") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg2,
		slog.Default(),
		WithQueueSize(1),
	)
	require.NoError(t, err)

	assert.NotNil(t, p)
	wg := &sync.WaitGroup{}

	wg.Go(func() {
		time.Sleep(time.Second * 2)
		_, err1 := p.Exec(ctx, &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
		require.Error(t, err1)
	})
	wg.Go(func() {
		time.Sleep(time.Second * 2)
		_, err2 := p.Exec(ctx, &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
		require.Error(t, err2)
	})

	re, err := p.Exec(ctx, &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	assert.NoError(t, err)
	res := <-re

	assert.NotNil(t, res)
	assert.NotNil(t, res.Body())
	assert.Empty(t, res.Context())

	assert.Equal(t, "hello world", res.Payload().String())
	wg.Wait()
	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

func Test_StaticPool_Echo(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg,
		slog.Default(),
	)
	assert.NoError(t, err)

	assert.NotNil(t, p)

	re, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	assert.NoError(t, err)
	res := <-re

	assert.NotNil(t, res)
	assert.NotNil(t, res.Body())
	assert.Empty(t, res.Context())

	assert.Equal(t, "hello", res.Payload().String())
	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

func Test_StaticPool_Echo_Context(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "head", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg,
		slog.Default(),
	)
	assert.NoError(t, err)

	assert.NotNil(t, p)

	re, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello"), Context: []byte("world")}, make(chan struct{}))
	assert.NoError(t, err)
	res := <-re

	assert.NotNil(t, res)
	assert.Empty(t, res.Body())
	assert.NotNil(t, res.Context())

	assert.Equal(t, "world", string(res.Context()))
	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

func Test_StaticPool_JobError(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "error", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg,
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	time.Sleep(time.Second * 2)

	res, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	assert.Error(t, err)
	assert.Nil(t, res)

	if errors.Is(errors.SoftJob, err) == false {
		t.Fatal("error should be of type errors.Exec")
	}

	assert.Contains(t, err.Error(), "hello")
	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

func Test_StaticPool_Broken_Replace(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "broken", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg,
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	time.Sleep(time.Second)
	res, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	assert.Error(t, err)
	assert.Nil(t, res)
	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

func Test_StaticPool_Broken_FromOutside(t *testing.T) {
	cfg2 := &pool.Config{
		NumWorkers:      1,
		AllocateTimeout: time.Second * 5,
		DestroyTimeout:  time.Second * 5,
	}

	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		cfg2,
		nil,
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)
	time.Sleep(time.Second)

	re, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	assert.NoError(t, err)

	res := <-re

	assert.NotNil(t, res)
	assert.NotNil(t, res.Body())
	assert.Empty(t, res.Context())

	assert.Equal(t, "hello", res.Payload().String())
	assert.Equal(t, 1, len(p.Workers()))

	// first creation
	time.Sleep(time.Second * 2)
	// killing random worker and expecting pool to replace it
	err = p.Workers()[0].Kill()
	if err != nil {
		t.Errorf("error killing the process: error %v", err)
	}

	// re-creation
	time.Sleep(time.Second * 2)
	list := p.Workers()
	for _, w := range list {
		assert.Equal(t, fsm.StateReady, w.State().CurrentState())
	}

	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

func Test_StaticPool_AllocateTimeout(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "delay", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      1,
			AllocateTimeout: time.Nanosecond * 1,
			DestroyTimeout:  time.Second * 2,
		},
		slog.Default(),
	)
	assert.Error(t, err)
	if !errors.Is(errors.WorkerAllocate, err) {
		t.Fatal("error should be of type WorkerAllocate")
	}
	assert.Nil(t, p)
}

func Test_StaticPool_Replace_Worker(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "pid", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      1,
			MaxJobs:         1,
			AllocateTimeout: time.Second * 5,
			DestroyTimeout:  time.Second,
		},
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	// prevent process is not ready
	time.Sleep(time.Second)

	var lastPID string
	lastPID = strconv.Itoa(int(p.Workers()[0].Pid()))

	re, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	require.NoError(t, err)
	res := <-re

	require.Equal(t, lastPID, string(res.Body()))

	for range 10 {
		re, err = p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
		require.NoError(t, err)

		res = <-re

		require.NotNil(t, res)
		require.NotNil(t, res.Body())
		require.Empty(t, res.Context())

		require.NotEqual(t, lastPID, string(res.Body()))
		lastPID = string(res.Body())
	}

	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

func Test_StaticPool_DebugAddRemove(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "pid", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			Debug:           true,
			AllocateTimeout: time.Second,
			DestroyTimeout:  time.Second,
		},
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	// prevent process is not ready
	time.Sleep(time.Second)
	assert.Len(t, p.Workers(), 0)

	var lastPID string
	re, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	assert.NoError(t, err)

	res := <-re

	assert.NotEqual(t, lastPID, string(res.Body()))

	assert.Len(t, p.Workers(), 0)

	err = p.AddWorker()
	assert.NoError(t, err)

	assert.Len(t, p.Workers(), 0)

	ctxT, cancel := context.WithTimeout(t.Context(), time.Microsecond)
	err = p.RemoveWorker(ctxT)
	assert.NoError(t, err)
	cancel()

	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

func Test_StaticPool_Debug_Worker(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "pid", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			Debug:           true,
			AllocateTimeout: time.Second,
			DestroyTimeout:  time.Second,
		},
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	// prevent process is not ready
	time.Sleep(time.Second)
	assert.Len(t, p.Workers(), 0)

	var lastPID string
	re, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	assert.NoError(t, err)

	res := <-re

	assert.NotEqual(t, lastPID, string(res.Body()))

	assert.Len(t, p.Workers(), 0)

	for range 10 {
		assert.Len(t, p.Workers(), 0)
		re, err = p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
		assert.NoError(t, err)
		res = <-re

		assert.NotNil(t, res)
		assert.NotNil(t, res.Body())
		assert.Empty(t, res.Context())

		assert.NotEqual(t, lastPID, string(res.Body()))
		lastPID = string(res.Body())
	}

	t.Cleanup(func() {
		p.Destroy(t.Context())
		p = nil
	})
}

// identical to replace but controlled on worker side
func Test_Static_Pool_Destroy_And_Close(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "delay", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      1,
			AllocateTimeout: time.Second,
			DestroyTimeout:  time.Second,
		},
		slog.Default(),
	)

	assert.NotNil(t, p)
	assert.NoError(t, err)

	t.Cleanup(func() {
		p.Destroy(t.Context())
		_, err = p.Exec(t.Context(), &payload.Payload{Body: []byte("100")}, make(chan struct{}))
		assert.Error(t, err)
		p = nil
	})
}

// identical to replace but controlled on worker side
func Test_Static_Pool_Destroy_And_Close_While_Wait(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "delay", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      1,
			AllocateTimeout: time.Second,
			DestroyTimeout:  time.Second,
		},
		slog.Default(),
	)

	assert.NotNil(t, p)
	assert.NoError(t, err)

	go func() {
		_, errP := p.Exec(t.Context(), &payload.Payload{Body: []byte("100")}, make(chan struct{}))
		assert.NoError(t, errP)
	}()

	time.Sleep(time.Second * 2)

	t.Cleanup(func() {
		p.Destroy(t.Context())
		_, err = p.Exec(t.Context(), &payload.Payload{Body: []byte("100")}, make(chan struct{}))
		assert.Error(t, err)
		p = nil
	})
}

// identical to replace but controlled on worker side
func Test_Static_Pool_Handle_Dead(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd {
			return exec.Command("php", "../../tests/slow-destroy.php", "echo", "pipes")
		},
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      5,
			AllocateTimeout: time.Second * 100,
			DestroyTimeout:  time.Second,
		},
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	time.Sleep(time.Second)

	for i := range p.Workers() {
		p.Workers()[i].State().Transition(fsm.StateErrored)
	}

	_, err = p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	assert.NoError(t, err)
	p.Destroy(t.Context())
}

// identical to replace but controlled on worker side
func Test_Static_Pool_Slow_Destroy(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd {
			return exec.Command("php", "../../tests/slow-destroy.php", "echo", "pipes")
		},
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      5,
			AllocateTimeout: time.Second,
			DestroyTimeout:  time.Second,
		},
		slog.Default(),
	)

	assert.NoError(t, err)
	assert.NotNil(t, p)
	p.Destroy(t.Context())
}

func Test_StaticPool_ResetTimeout(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		// sleep for the 3 seconds
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/sleep.php", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			Debug:           false,
			NumWorkers:      2,
			AllocateTimeout: time.Second * 100,
			DestroyTimeout:  time.Second * 100,
			ResetTimeout:    time.Second * 3,
		},
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	go func() {
		_, _ = p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	}()

	time.Sleep(time.Second)

	err = p.Reset(t.Context())
	assert.NoError(t, err)

	t.Cleanup(func() { p.Destroy(t.Context()) })
}

func Test_StaticPool_NoFreeWorkers(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		// sleep for the 3 seconds
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/sleep.php", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			Debug:           false,
			NumWorkers:      1,
			AllocateTimeout: time.Second,
			DestroyTimeout:  time.Second,
			Supervisor:      nil,
		},
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	go func() {
		_, _ = p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	}()

	time.Sleep(time.Second)
	res, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	assert.Error(t, err)
	assert.Nil(t, res)

	time.Sleep(time.Second)
	t.Cleanup(func() { p.Destroy(t.Context()) })
}

// identical to replace but controlled on worker side
func Test_StaticPool_Stop_Worker(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "stop", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      1,
			AllocateTimeout: time.Second,
			DestroyTimeout:  time.Second,
		},
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		p.Destroy(ctx)
	})
	time.Sleep(time.Second)

	var lastPID string
	lastPID = strconv.Itoa(int(p.Workers()[0].Pid()))

	re, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	assert.NoError(t, err)

	res := <-re

	assert.Equal(t, lastPID, string(res.Body()))

	for range 10 {
		re, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))

		res := <-re

		assert.NoError(t, err)
		assert.NotNil(t, res)
		assert.NotNil(t, res.Body())
		assert.Empty(t, res.Context())

		assert.NotEqual(t, lastPID, string(res.Body()))
		lastPID = string(res.Body())
	}
}

func Test_StaticPool_QueueSize(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		// sleep for the 3 seconds
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/sleep_short.php", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			Debug:           false,
			NumWorkers:      1,
			AllocateTimeout: time.Second,
			DestroyTimeout:  time.Second,
			Supervisor:      nil,
		},
		slog.Default(),
	)
	assert.NoError(t, err)
	assert.NotNil(t, p)

	for range 10 {
		go func() {
			_, _ = p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
		}()
	}

	time.Sleep(time.Second)
	require.LessOrEqual(t, p.QueueSize(), uint64(10))
	time.Sleep(time.Second * 20)
	require.Less(t, p.QueueSize(), uint64(10))
	t.Cleanup(func() { p.Destroy(t.Context()) })
}

// identical to replace but controlled on worker side
func Test_Static_Pool_WrongCommand1(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd {
			return exec.Command("phg", "../../tests/slow-destroy.php", "echo", "pipes")
		},
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      5,
			AllocateTimeout: time.Second,
			DestroyTimeout:  time.Second,
		},
		slog.Default(),
	)

	assert.Error(t, err)
	assert.Nil(t, p)
}

// identical to replace but controlled on worker side
func Test_Static_Pool_WrongCommand2(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      5,
			AllocateTimeout: time.Second,
			DestroyTimeout:  time.Second,
		},
		slog.Default(),
	)

	assert.Error(t, err)
	assert.Nil(t, p)
}

func Test_CRC_WithPayload(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/crc_error.php") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg,
		slog.Default(),
	)
	assert.Error(t, err)
	data := err.Error()
	assert.Contains(t, data, "warning: some weird php erro")
	require.Nil(t, p)
}

/*
	PTR:

Benchmark_Pool_Echo-32    	   49076	     29926 ns/op	    8016 B/op	      20 allocs/op
Benchmark_Pool_Echo-32    	   47257	     30779 ns/op	    8047 B/op	      20 allocs/op
Benchmark_Pool_Echo-32    	   46737	     29440 ns/op	    8065 B/op	      20 allocs/op
Benchmark_Pool_Echo-32    	   51177	     29074 ns/op	    7981 B/op	      20 allocs/op
Benchmark_Pool_Echo-32    	   51764	     28319 ns/op	    8012 B/op	      20 allocs/op
Benchmark_Pool_Echo-32    	   54054	     30714 ns/op	    7987 B/op	      20 allocs/op
Benchmark_Pool_Echo-32    	   54391	     30689 ns/op	    8055 B/op	      20 allocs/op

VAL:
Benchmark_Pool_Echo-32    	   47936	     28679 ns/op	    7942 B/op	      19 allocs/op
Benchmark_Pool_Echo-32    	   49010	     29830 ns/op	    7970 B/op	      19 allocs/op
Benchmark_Pool_Echo-32    	   46771	     29031 ns/op	    8014 B/op	      19 allocs/op
Benchmark_Pool_Echo-32    	   47760	     30517 ns/op	    7955 B/op	      19 allocs/op
Benchmark_Pool_Echo-32    	   48148	     29816 ns/op	    7950 B/op	      19 allocs/op
Benchmark_Pool_Echo-32    	   52705	     29809 ns/op	    7979 B/op	      19 allocs/op
Benchmark_Pool_Echo-32    	   54374	     27776 ns/op	    7947 B/op	      19 allocs/op
*/
func Benchmark_Pool_Echo(b *testing.B) {
	p, err := NewPool(
		b.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg,
		slog.Default(),
	)
	if err != nil {
		b.Fatal(err)
	}

	bd := make([]byte, 1024)
	c := make([]byte, 1024)

	pld := &payload.Payload{
		Context: c,
		Body:    bd,
	}

	b.ReportAllocs()
	sc := make(chan struct{})
	for b.Loop() {
		_, err = p.Exec(b.Context(), pld, sc)
		assert.NoError(b, err)
	}
}

// Benchmark_Pool_Echo_Batched-32          366996          2873 ns/op        1233 B/op          24 allocs/op
// PTR -> Benchmark_Pool_Echo_Batched-32    	  406839	      2900 ns/op	    1059 B/op	      23 allocs/op
// PTR -> Benchmark_Pool_Echo_Batched-32    	  413312	      2904 ns/op	    1067 B/op	      23 allocs/op
func Benchmark_Pool_Echo_Batched(b *testing.B) {
	p, err := NewPool(
		b.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      uint64(runtime.NumCPU()), //nolint:gosec
			AllocateTimeout: time.Second * 100,
			DestroyTimeout:  time.Second,
		},
		slog.Default(),
	)
	assert.NoError(b, err)
	b.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		p.Destroy(ctx)
	})

	bd := make([]byte, 1024)
	c := make([]byte, 1024)

	pld := &payload.Payload{
		Context: c,
		Body:    bd,
	}

	b.ReportAllocs()

	var wg sync.WaitGroup
	sc := make(chan struct{})
	for b.Loop() {
		wg.Go(func() {
			if _, err := p.Exec(b.Context(), pld, sc); err != nil {
				b.Fail()
				l.Println(err)
			}
		})
	}

	wg.Wait()
}

// Benchmark_Pool_Echo_Replaced-32    	     104/100	  10900218 ns/op	   52365 B/op	     125 allocs/op
func Benchmark_Pool_Echo_Replaced(b *testing.B) {
	p, err := NewPool(
		b.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      1,
			MaxJobs:         1,
			AllocateTimeout: time.Second,
			DestroyTimeout:  time.Second,
		},
		slog.Default(),
	)
	assert.NoError(b, err)
	b.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		p.Destroy(ctx)
	})

	b.ReportAllocs()

	sc := make(chan struct{})
	for b.Loop() {
		if _, err := p.Exec(b.Context(), &payload.Payload{Body: []byte("hello")}, sc); err != nil {
			b.Fail()
			l.Println(err)
		}
	}
}

// BenchmarkToStringUnsafe-12    	566317729	         1.91 ns/op	       0 B/op	       0 allocs/op
// BenchmarkToStringUnsafe-32    	1000000000	         0.4434 ns/op	       0 B/op	       0 allocs/op
func BenchmarkToStringUnsafe(b *testing.B) {
	testPayload := []byte(
		"falsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtojfalsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtojfalsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtojfalsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtojfalsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtojfalsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtojfalsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtoj",
	)

	b.ReportAllocs()

	for b.Loop() {
		res := unsafe.String(unsafe.SliceData(testPayload), len(testPayload))
		_ = res
	}
}

// BenchmarkToStringSafe-32    	 8017846	       182.5 ns/op	     896 B/op	       1 allocs/op
// inline BenchmarkToStringSafe-12    	28926276	        46.6 ns/op	     128 B/op	       1 allocs/op
func BenchmarkToStringSafe(b *testing.B) {
	testPayload := []byte(
		"falsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtojfalsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtojfalsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtojfalsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtojfalsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtojfalsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtojfalsflasjlifjwpoihejfoiwejow{}{}{}{}jelfjasjfhwaopiehjtopwhtgohrgouahsgkljasdlfjasl;fjals;jdflkndgouwhetopwqhjtoj",
	)

	b.ReportAllocs()

	for b.Loop() {
		res := toStringNotFun(testPayload)
		_ = res
	}
}

func toStringNotFun(data []byte) string {
	return string(data)
}

// ==================== Pool Lifecycle Edge Cases ====================

// TestPool_ExecAfterDestroy verifies that Exec after Destroy returns a clean error, not a panic.
// In production, HTTP handlers may hold pool references after config-reload triggers Destroy.
func TestPool_ExecAfterDestroy(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      1,
			AllocateTimeout: time.Second * 5,
			DestroyTimeout:  time.Second * 5,
		},
		slog.Default(),
	)
	require.NoError(t, err)
	require.NotNil(t, p)

	// Verify pool works before destroy
	r, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	require.NoError(t, err)
	resp := <-r
	assert.Equal(t, []byte("hello"), resp.Body())

	// Destroy the pool
	p.Destroy(t.Context())

	// Exec after Destroy — must return WatcherStopped error, not panic
	_, err = p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	require.Error(t, err)
	assert.True(t, errors.Is(errors.WatcherStopped, err), "expected WatcherStopped, got: %v", err)
}

// TestPool_MaxQueueSize_Zero_AllowsRequests verifies that QueueSize=0 means unlimited.
// The `maxQueueSize != 0` guard in Exec() is essential.
// Without it, 0 >= 0 would block ALL requests.
func TestPool_MaxQueueSize_Zero_AllowsRequests(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      uint64(runtime.NumCPU()), //nolint:gosec
			AllocateTimeout: time.Second * 5,
			DestroyTimeout:  time.Second * 5,
		},
		slog.Default(),
		WithQueueSize(0), // explicitly zero
	)
	require.NoError(t, err)
	require.NotNil(t, p)
	t.Cleanup(func() { p.Destroy(t.Context()) })

	// All 10 sequential requests should succeed
	for range 10 {
		r, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
		require.NoError(t, err)
		resp := <-r
		assert.Equal(t, []byte("hello"), resp.Body())
	}
}

// TestPool_Reset_WhileExecInProgress verifies Reset works while an Exec is in progress.
// This is the SIGHUP / config reload scenario. Reset must wait for in-flight work.
func TestPool_Reset_WhileExecInProgress(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/sleep_short.php") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      1,
			AllocateTimeout: time.Second * 10,
			DestroyTimeout:  time.Second * 10,
			ResetTimeout:    time.Second * 10,
		},
		slog.Default(),
	)
	require.NoError(t, err)
	require.NotNil(t, p)
	t.Cleanup(func() { p.Destroy(t.Context()) })

	// Get initial worker PID
	workers := p.Workers()
	require.Len(t, workers, 1)
	pidBefore := workers[0].Pid()

	// Start a slow exec in the background
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	}()

	// Give the exec time to start
	time.Sleep(time.Millisecond * 500)

	// Reset while exec is in progress
	err = p.Reset(t.Context())
	require.NoError(t, err)

	// Wait for in-flight exec to complete
	<-done

	// Pool should work with a new worker
	r, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
	require.NoError(t, err)
	resp := <-r
	require.NoError(t, resp.Error())
	// sleep_short.php responds with an empty payload, which can be nil or a zero-length slice
	assert.Empty(t, resp.Body())

	// New worker should have different PID
	workers2 := p.Workers()
	require.Len(t, workers2, 1)
	assert.NotEqual(t, pidBefore, workers2[0].Pid())
}

// TestPool_ConcurrentExec_MaxJobs1 verifies pool works correctly when workers are replaced after each job.
// MaxJobs=1 triggers replacement after every request. If the replacement races with next Exec, deadlock.
func TestPool_ConcurrentExec_MaxJobs1(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "pid", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      2,
			MaxJobs:         1,
			AllocateTimeout: time.Second * 5,
			DestroyTimeout:  time.Second * 5,
		},
		slog.Default(),
	)
	require.NoError(t, err)
	require.NotNil(t, p)
	t.Cleanup(func() { p.Destroy(t.Context()) })

	time.Sleep(time.Second)

	// Track PIDs across sequential requests
	seenPIDs := make(map[string]struct{})

	for range 10 {
		r, err := p.Exec(t.Context(), &payload.Payload{Body: []byte("hello")}, make(chan struct{}))
		require.NoError(t, err)
		resp := <-r
		require.NotNil(t, resp.Body())
		seenPIDs[string(resp.Body())] = struct{}{}
	}

	// With MaxJobs=1, workers get replaced — we should see multiple different PIDs
	assert.Greater(t, len(seenPIDs), 1, "should see different PIDs due to MaxJobs=1 replacement")
}

// TestPool_ExecEmptyPayload verifies that Exec with empty payload returns a clear error.
func TestPool_ExecEmptyPayload(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		testCfg,
		slog.Default(),
	)
	require.NoError(t, err)
	require.NotNil(t, p)
	t.Cleanup(func() { p.Destroy(t.Context()) })

	_, err = p.Exec(t.Context(), &payload.Payload{Body: nil, Context: nil}, make(chan struct{}))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "payload can not be empty")
}

func Test_StaticPool_RepeatedDestroy_ReturnsQuickly(t *testing.T) {
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd { return exec.Command("php", "../../tests/client.php", "echo", "pipes") },
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      1,
			AllocateTimeout: time.Second * 5,
			DestroyTimeout:  time.Second * 5,
		},
		slog.Default(),
	)
	require.NoError(t, err)

	p.Destroy(t.Context())

	start := time.Now()
	p.Destroy(t.Context())
	assert.Less(t, time.Since(start), time.Second*2, "repeated Destroy must return quickly")
}

func Test_StaticPool_DestroyAbortsInflightSpawn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("pgrep is not available on windows")
	}
	before := childPids(t)

	var spawnCalls atomic.Int32
	p, err := NewPool(
		t.Context(),
		func(cmd []string) *exec.Cmd {
			if spawnCalls.Add(1) == 1 {
				return exec.Command("php", "../../tests/client.php", "echo", "pipes")
			}
			// starts but never completes the pid handshake
			return exec.Command("sleep", "60")
		},
		pipe.NewPipeFactory(slog.Default()),
		&pool.Config{
			NumWorkers:      1,
			AllocateTimeout: time.Second * 8,
			DestroyTimeout:  time.Second * 10,
		},
		slog.Default(),
	)
	require.NoError(t, err)

	addErr := make(chan error, 1)
	go func() { addErr <- p.AddWorker() }()

	// let AddWorker block in the pid handshake
	time.Sleep(time.Millisecond * 300)

	start := time.Now()
	p.Destroy(t.Context())
	elapsed := time.Since(start)

	assert.Less(t, elapsed, time.Second*4, "Destroy must abort an in-flight spawn")
	require.Error(t, <-addErr)

	assert.Eventually(t, func() bool {
		return len(newChildren(t, before)) == 0
	}, time.Second*5, time.Millisecond*250, "the aborted spawn must be reaped")
}

type poolLogEntry struct {
	level slog.Level
	msg   string
}

type poolTestLogHandler struct {
	mu      sync.Mutex
	entries []poolLogEntry
}

func (h *poolTestLogHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *poolTestLogHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.entries = append(h.entries, poolLogEntry{level: r.Level, msg: r.Message})
	return nil
}

func (h *poolTestLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *poolTestLogHandler) WithGroup(string) slog.Handler { return h }

func (h *poolTestLogHandler) countMessage(substr string, level slog.Level) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	count := 0
	for _, entry := range h.entries {
		if entry.level == level && strings.Contains(entry.msg, substr) {
			count++
		}
	}
	return count
}

func (h *poolTestLogHandler) hasMessage(substr string, level slog.Level) bool {
	return h.countMessage(substr, level) > 0
}

func (h *poolTestLogHandler) hasAnyMessage(substr string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, entry := range h.entries {
		if strings.Contains(entry.msg, substr) {
			return true
		}
	}
	return false
}

func Test_StderrLoggerRouting(t *testing.T) {
	const (
		stderrMsg1   = "worker-stderr-1"
		stderrMsg2   = "worker-stderr-2"
		allocatedMsg = "worker is allocated"
		destroyMsg   = "destroy signal received"
	)

	cases := []struct {
		name              string
		useStderrLogger   bool
		nilStderrLogger   bool
		expectInStderrLog bool
	}{
		{
			name:              "dedicated stderr logger on initial spawn and respawn",
			useStderrLogger:   true,
			expectInStderrLog: true,
		},
		{
			name:              "fallback when stderr logger omitted",
			useStderrLogger:   false,
			expectInStderrLog: false,
		},
		{
			name:              "fallback when stderr logger is nil",
			useStderrLogger:   true,
			nilStderrLogger:   true,
			expectInStderrLog: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mainHandler := &poolTestLogHandler{}
			mainLog := slog.New(mainHandler)

			stderrHandler := &poolTestLogHandler{}
			stderrLog := slog.New(stderrHandler)

			var opts []Options
			if tc.useStderrLogger {
				if tc.nilStderrLogger {
					opts = append(opts, WithStderrLogger(nil))
				} else {
					opts = append(opts, WithStderrLogger(stderrLog))
				}
			}

			p, err := NewPool(
				t.Context(),
				func([]string) *exec.Cmd {
					return exec.Command("php", "../../tests/client.php", "stderr", "pipes")
				},
				pipe.NewPipeFactory(mainLog),
				&pool.Config{
					NumWorkers:      1,
					MaxJobs:         1,
					AllocateTimeout: 10 * time.Second,
					DestroyTimeout:  10 * time.Second,
				},
				mainLog,
				opts...,
			)
			require.NoError(t, err)
			t.Cleanup(func() { p.Destroy(context.Background()) })

			for _, body := range []string{stderrMsg1, stderrMsg2} {
				respCh, execErr := p.Exec(t.Context(), &payload.Payload{Body: []byte(body)}, make(chan struct{}))
				require.NoError(t, execErr)
				resp := <-respCh
				require.NoError(t, resp.Error())
				assert.Equal(t, []byte("ok"), resp.Body())
			}

			// Wait for the respawn after MaxJobs=1 and stderr pipe reads before destroying the pool.
			require.Eventually(t, func() bool {
				target := mainHandler
				if tc.expectInStderrLog {
					target = stderrHandler
				}
				return mainHandler.countMessage(allocatedMsg, slog.LevelDebug) >= 2 &&
					target.hasMessage(stderrMsg1, slog.LevelInfo) &&
					target.hasMessage(stderrMsg2, slog.LevelInfo)
			}, 10*time.Second, 10*time.Millisecond)

			p.Destroy(t.Context())

			if tc.expectInStderrLog {
				assert.False(t, mainHandler.hasAnyMessage(stderrMsg1))
				assert.False(t, mainHandler.hasAnyMessage(stderrMsg2))
			} else {
				assert.False(t, stderrHandler.hasAnyMessage(stderrMsg1))
				assert.False(t, stderrHandler.hasAnyMessage(stderrMsg2))
			}

			assert.True(t, mainHandler.hasMessage(destroyMsg, slog.LevelInfo))
			assert.False(t, stderrHandler.hasAnyMessage(allocatedMsg))
			assert.False(t, stderrHandler.hasAnyMessage(destroyMsg))
		})
	}
}
